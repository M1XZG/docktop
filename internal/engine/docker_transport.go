package engine

import (
	"context"
	"io"
	"net"
	"net/http"
	"os/exec"
	"sync"
	"time"
)

// Docker's raw stdio transport preserves its context, SSH, TLS and named-pipe
// handling while allowing us to read unrounded Engine API counters.
func dockerTransport(args []string) *http.Transport {
	return &http.Transport{
		MaxConnsPerHost:       8,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 25 * time.Second,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			cmd := exec.Command("docker", append(append([]string{}, args...), "system", "dial-stdio")...)
			input, err := cmd.StdinPipe()
			if err != nil {
				return nil, err
			}
			output, err := cmd.StdoutPipe()
			if err != nil {
				input.Close()
				return nil, err
			}
			if err = ctx.Err(); err == nil {
				err = cmd.Start()
			}
			if err != nil {
				input.Close()
				output.Close()
				return nil, err
			}
			return &stdioConn{input: input, output: output, cmd: cmd}, nil
		},
	}
}

type stdioConn struct {
	input  io.WriteCloser
	output io.ReadCloser
	cmd    *exec.Cmd
	once   sync.Once
}

func (c *stdioConn) Read(p []byte) (int, error)  { return c.output.Read(p) }
func (c *stdioConn) Write(p []byte) (int, error) { return c.input.Write(p) }
func (c *stdioConn) Close() error {
	c.once.Do(func() {
		_ = c.input.Close()
		_ = c.output.Close()
		_ = c.cmd.Process.Kill()
		_ = c.cmd.Wait()
	})
	return nil
}

type stdioAddr string

func (a stdioAddr) Network() string       { return "docker-stdio" }
func (a stdioAddr) String() string        { return string(a) }
func (c *stdioConn) LocalAddr() net.Addr  { return stdioAddr("docktop") }
func (c *stdioConn) RemoteAddr() net.Addr { return stdioAddr("docker") }

// Request cancellation closes the pipe. There is no socket deadline to set.
func (c *stdioConn) SetDeadline(time.Time) error      { return nil }
func (c *stdioConn) SetReadDeadline(time.Time) error  { return nil }
func (c *stdioConn) SetWriteDeadline(time.Time) error { return nil }
