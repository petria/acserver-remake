package protocol

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestMessageCatalog(t *testing.T) {
	data, err := os.ReadFile("../../protocol/messages.json")
	if err != nil {
		t.Fatal(err)
	}
	var catalog struct {
		Messages []struct {
			ID        string `json:"id"`
			Direction string `json:"direction"`
			Status    string `json:"status"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog.Messages) == 0 {
		t.Fatal("catalog is empty")
	}
	for _, message := range catalog.Messages {
		if !strings.HasPrefix(message.ID, "0x") {
			t.Errorf("invalid message ID %q", message.ID)
		}
		switch message.Status {
		case "implemented", "partial", "unknown":
		default:
			t.Errorf("invalid status for %s: %q", message.ID, message.Status)
		}
		if message.Direction == "" {
			t.Errorf("missing direction for %s", message.ID)
		}
	}
}
