# Native SSH deployment action

This composite action runs a Bash script or copies one regular checkout file to
the test server using the runner's Python 3 and OpenSSH. It does not download
additional tools or modify the runner's SSH configuration.

The private key is written to a temporary file with mode 0600 and removed on
exit. Remote scripts receive forwarded environment values through stdin, so
quotes, newlines, and shell characters remain literal. A single host-key scan
is reused during a job through `RUNNER_TEMP`.

Run the adapter tests with:

```sh
python3 -m unittest discover -s .github/actions/remote -v
```
