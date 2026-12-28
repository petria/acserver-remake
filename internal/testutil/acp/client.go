package acp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"acserver/internal/protocol"
)

const DefaultTimeout = 2 * time.Second

// Client is a network-level ACP client. TCP and UDP use separate sockets so
// scenarios can exercise the same association flow as the game client.
type Client struct {
	tcp       net.Conn
	udp       *net.UDPConn
	udpServer *net.UDPAddr
	writeMu   sync.Mutex
	closeOnce sync.Once
	closeErr  error
}

// Dial connects to a server and creates a local UDP socket. If udpServer is
// nil, the UDP port is taken from tcpAddress.
func Dial(tcpAddress string, udpServer *net.UDPAddr) (*Client, error) {
	return DialContext(context.Background(), tcpAddress, udpServer)
}

// DialContext is Dial with cancellation and deadline support.
func DialContext(ctx context.Context, tcpAddress string, udpServer *net.UDPAddr) (*Client, error) {
	dialer := net.Dialer{Timeout: DefaultTimeout}
	tcpConn, err := dialer.DialContext(ctx, "tcp", tcpAddress)
	if err != nil {
		return nil, fmt.Errorf("acp: dial TCP %s: %w", tcpAddress, err)
	}
	if udpServer == nil {
		resolved, resolveErr := net.ResolveTCPAddr("tcp", tcpAddress)
		if resolveErr != nil {
			_ = tcpConn.Close()
			return nil, fmt.Errorf("acp: resolve TCP address: %w", resolveErr)
		}
		udpServer = &net.UDPAddr{IP: resolved.IP, Port: resolved.Port}
	}
	udpConn, err := net.ListenUDP("udp", &net.UDPAddr{Port: 0})
	if err != nil {
		_ = tcpConn.Close()
		return nil, fmt.Errorf("acp: listen UDP: %w", err)
	}
	return NewClient(tcpConn, udpConn, udpServer), nil
}

// NewClient wraps existing sockets. It is useful for tests with in-memory or
// preconfigured connections.
func NewClient(tcp net.Conn, udp *net.UDPConn, udpServer *net.UDPAddr) *Client {
	return &Client{tcp: tcp, udp: udp, udpServer: udpServer}
}

// Close closes both sockets. It is safe to call more than once.
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		var errs []error
		if c.tcp != nil {
			if err := c.tcp.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
				errs = append(errs, err)
			}
		}
		if c.udp != nil {
			if err := c.udp.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
				errs = append(errs, err)
			}
		}
		c.closeErr = errors.Join(errs...)
	})
	return c.closeErr
}

// SendTCP sends one length-prefixed ACP payload.
func (c *Client) SendTCP(payload []byte) error {
	return c.SendTCPBatch(payload)
}

// SendTCPBatch writes several ACP payloads as consecutive TCP frames. This is
// useful for reproducing a single game-client write containing multiple
// messages.
func (c *Client) SendTCPBatch(payloads ...[]byte) error {
	if c.tcp == nil {
		return errors.New("acp: TCP connection is nil")
	}
	var frames []byte
	for _, payload := range payloads {
		frame, err := protocol.MarshalTCPFrame(payload)
		if err != nil {
			return err
		}
		frames = append(frames, frame...)
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := c.tcp.SetWriteDeadline(time.Now().Add(DefaultTimeout)); err != nil {
		return fmt.Errorf("acp: set TCP write deadline: %w", err)
	}
	if err := writeFull(c.tcp, frames); err != nil {
		return fmt.Errorf("acp: write TCP: %w", err)
	}
	return nil
}

// ReadTCP reads one length-prefixed ACP payload with a timeout.
func (c *Client) ReadTCP(timeout time.Duration) ([]byte, error) {
	if c.tcp == nil {
		return nil, errors.New("acp: TCP connection is nil")
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if err := c.tcp.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return nil, fmt.Errorf("acp: set TCP read deadline: %w", err)
	}
	payload, err := protocol.ReadTCPFrame(c.tcp)
	if err != nil {
		return nil, fmt.Errorf("acp: read TCP: %w", err)
	}
	return payload, nil
}

// SendUDP sends one datagram to the server address supplied at dial time.
func (c *Client) SendUDP(payload []byte) error {
	if c.udp == nil || c.udpServer == nil {
		return errors.New("acp: UDP connection is not configured")
	}
	if len(payload) > protocol.MaxPacketSize {
		return fmt.Errorf("acp: UDP payload exceeds %d bytes", protocol.MaxPacketSize)
	}
	if _, err := c.udp.WriteToUDP(payload, c.udpServer); err != nil {
		return fmt.Errorf("acp: write UDP: %w", err)
	}
	return nil
}

// ReadUDP reads one datagram with a timeout.
func (c *Client) ReadUDP(timeout time.Duration) ([]byte, error) {
	if c.udp == nil {
		return nil, errors.New("acp: UDP connection is nil")
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if err := c.udp.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return nil, fmt.Errorf("acp: set UDP read deadline: %w", err)
	}
	buffer := make([]byte, 64*1024)
	n, _, err := c.udp.ReadFromUDP(buffer)
	if err != nil {
		return nil, fmt.Errorf("acp: read UDP: %w", err)
	}
	if n > protocol.MaxPacketSize {
		return nil, fmt.Errorf("acp: UDP datagram exceeds %d bytes", protocol.MaxPacketSize)
	}
	return append([]byte(nil), buffer[:n]...), nil
}

// LocalUDPAddr returns the local UDP endpoint used by this client.
func (c *Client) LocalUDPAddr() *net.UDPAddr {
	if c.udp == nil {
		return nil
	}
	address, ok := c.udp.LocalAddr().(*net.UDPAddr)
	if !ok || address == nil {
		return nil
	}
	copyAddress := *address
	return &copyAddress
}

func writeFull(writer io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := writer.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}
