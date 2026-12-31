package streamegress

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/stergiotis/boxer/public/extbin"
	"github.com/stergiotis/boxer/public/observability/eh"
)

const (
	// endGrace is how long ssh gets to exit once its output ended or it was
	// asked to stop.
	endGrace = 2 * time.Second
	// stderrKept is how much of what ssh printed last is kept.
	stderrKept = 8 << 10
	// detailMax bounds the part of it an error quotes, in runes.
	detailMax = 300
)

// SSHFailureE is why ssh gave up.
type SSHFailureE uint8

const (
	// SSHFailureOther is anything the other kinds do not cover; Detail says
	// what ssh printed.
	SSHFailureOther SSHFailureE = iota
	// SSHFailureHostKeyUnknown: this machine has no key on record for the
	// host.
	SSHFailureHostKeyUnknown
	// SSHFailureHostKeyChanged: the host shows another key than the one on
	// record.
	SSHFailureHostKeyChanged
	// SSHFailureLogin: the host accepted none of the keys offered.
	SSHFailureLogin
	// SSHFailureForwardRefused: the host does not allow forwards to the
	// target.
	SSHFailureForwardRefused
	// SSHFailureTarget: the host was reached, and the target did not answer
	// it.
	SSHFailureTarget
)

// SSHError ends a connection whose ssh process failed.
type SSHError struct {
	Kind SSHFailureE
	// Command is what reaches the same SSH host from a terminal.
	Command string
	// Target is the address on the far side.
	Target string
	// Detail is what ssh printed last. Part of it may come from the server.
	Detail string
}

func (inst *SSHError) Error() (s string) {
	switch inst.Kind {
	case SSHFailureHostKeyUnknown:
		return "the SSH host's key is not known on this machine; run “" + inst.Command + "” in a terminal once and accept it"
	case SSHFailureHostKeyChanged:
		return "the SSH host shows another key than the one this machine has on record; find out why before connecting again"
	case SSHFailureLogin:
		return "the SSH host refused the login; it needs a key from the SSH agent or from a file without a passphrase. “" + inst.Command + "” in a terminal shows more"
	case SSHFailureForwardRefused:
		return "the SSH host does not allow a connection to " + inst.Target
	case SSHFailureTarget:
		return "the SSH host was reached, but nothing answers there at " + inst.Target
	}
	if inst.Detail == "" {
		return "ssh ended without saying why"
	}
	return "ssh ended: " + inst.Detail
}

// sshOptions hold whatever the person's SSH configuration says, because ssh
// takes the first value it gets for an option.
var sshOptions = []string{
	// Nothing can answer a prompt, and an unknown host is refused.
	"BatchMode=yes",
	"StrictHostKeyChecking=yes",
	// The connection carries one stream and nothing beside it. A shared
	// master would bring the options it was started with.
	"ClearAllForwardings=yes",
	"ForwardAgent=no",
	"ForwardX11=no",
	"PermitLocalCommand=no",
	"ControlMaster=no",
	"ControlPath=none",
	// A dead network ends the connection.
	"ConnectTimeout=15",
	"ServerAliveInterval=5",
	"ServerAliveCountMax=2",
	// Why a forward failed is said at this level.
	"LogLevel=INFO",
}

// sshArgs are the arguments of ssh for one connection to addr.
func sshArgs(addr address) (args []string) {
	for _, o := range sshOptions {
		args = append(args, "-o", o)
	}
	if addr.sshPort != "" {
		args = append(args, "-p", addr.sshPort)
	}
	return append(args, "-T", "-W", addr.target, "--", addr.destination())
}

// sshCommand is what a person types to reach the same host.
func sshCommand(addr address) (s string) {
	if addr.sshPort != "" {
		return "ssh -p " + addr.sshPort + " " + addr.destination()
	}
	return "ssh " + addr.destination()
}

// sshConn is one forwarded connection: the input and the output of an ssh
// process. Deadlines rest on the pipes' own, which Windows does not have.
type sshConn struct {
	addr address
	// stop ends the process: SIGTERM, and SIGKILL after endGrace.
	stop   context.CancelFunc
	in     *os.File
	out    *os.File
	stderr *tail

	// done is closed once the process was reaped; waitErr is valid then.
	done    chan struct{}
	waitErr error
}

var _ net.Conn = (*sshConn)(nil)

// startSSH starts ssh for one connection to addr. It returns before ssh has
// connected; a failure to do so is the error of the first read or write. The
// process ends with ctx.
func startSSH(ctx context.Context, addr address) (conn *sshConn, err error) {
	ctx, stop := context.WithCancel(ctx)
	defer func() {
		if err != nil {
			stop()
		}
	}()
	cmd, err := extbin.Ssh.Command(ctx, extbin.Opts{}, sshArgs(addr)...)
	if err != nil {
		return nil, err
	}
	childIn, in, err := os.Pipe()
	if err != nil {
		return nil, eh.Errorf("unable to make a pipe for ssh: %w", err)
	}
	out, childOut, err := os.Pipe()
	if err != nil {
		_, _ = childIn.Close(), in.Close()
		return nil, eh.Errorf("unable to make a pipe for ssh: %w", err)
	}
	conn = &sshConn{addr: addr, stop: stop, in: in, out: out, stderr: &tail{max: stderrKept}, done: make(chan struct{})}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = childIn, childOut, conn.stderr
	// SIGTERM lets ssh end the commands it started itself. The delay also
	// covers one of them that keeps stderr open.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = endGrace
	err = cmd.Start()
	_, _ = childIn.Close(), childOut.Close()
	if err != nil {
		_, _ = in.Close(), out.Close()
		return nil, eh.Errorf("unable to start ssh: %w", err)
	}
	go func() {
		conn.waitErr = cmd.Wait()
		close(conn.done)
		stop()
	}()
	return conn, nil
}

// Read implements [net.Conn]. When ssh ended by itself with a failure, that
// is the error, and not [io.EOF].
func (inst *sshConn) Read(p []byte) (n int, err error) {
	n, err = inst.out.Read(p)
	if errors.Is(err, io.EOF) {
		err = inst.endError()
	}
	return n, closedAsNet(err)
}

// Write implements [net.Conn].
func (inst *sshConn) Write(p []byte) (n int, err error) {
	n, err = inst.in.Write(p)
	if errors.Is(err, syscall.EPIPE) {
		if end := inst.endError(); !errors.Is(end, io.EOF) {
			err = end
		}
	}
	return n, closedAsNet(err)
}

func closedAsNet(err error) error {
	if errors.Is(err, os.ErrClosed) {
		return net.ErrClosed
	}
	return err
}

// endError waits for the process, whose output ended, and says why it did.
func (inst *sshConn) endError() (err error) {
	select {
	case <-inst.done:
	case <-time.After(endGrace):
		return io.EOF
	}
	if inst.waitErr == nil || errors.Is(inst.waitErr, exec.ErrWaitDelay) {
		return io.EOF
	}
	return classify(inst.addr, inst.stderr.String())
}

// Close implements [net.Conn]. It asks ssh to stop and does not wait for that.
func (inst *sshConn) Close() (err error) {
	_, _ = inst.in.Close(), inst.out.Close()
	inst.stop()
	return nil
}

// LocalAddr implements [net.Conn].
func (inst *sshConn) LocalAddr() (a net.Addr) { return streamAddr("ssh") }

// RemoteAddr implements [net.Conn].
func (inst *sshConn) RemoteAddr() (a net.Addr) { return streamAddr(inst.addr.String()) }

// SetDeadline implements [net.Conn].
func (inst *sshConn) SetDeadline(t time.Time) (err error) {
	return errors.Join(inst.SetReadDeadline(t), inst.SetWriteDeadline(t))
}

// SetReadDeadline implements [net.Conn].
func (inst *sshConn) SetReadDeadline(t time.Time) (err error) {
	return closedAsNet(inst.out.SetReadDeadline(t))
}

// SetWriteDeadline implements [net.Conn].
func (inst *sshConn) SetWriteDeadline(t time.Time) (err error) {
	return closedAsNet(inst.in.SetWriteDeadline(t))
}

type streamAddr string

func (inst streamAddr) Network() (s string) { return "stream" }
func (inst streamAddr) String() (s string)  { return string(inst) }

// classify turns what ssh printed into an error. The phrases are OpenSSH's,
// which are the same in every locale; other text ends up in Detail.
func classify(addr address, stderr string) (e *SSHError) {
	e = &SSHError{Command: sshCommand(addr), Target: addr.target, Detail: lastLines(stderr)}
	switch {
	case strings.Contains(stderr, "HOST IDENTIFICATION HAS CHANGED"):
		e.Kind = SSHFailureHostKeyChanged
	case strings.Contains(stderr, "Host key verification failed"):
		e.Kind = SSHFailureHostKeyUnknown
	case strings.Contains(stderr, "administratively prohibited"):
		e.Kind = SSHFailureForwardRefused
	case strings.Contains(stderr, "stdio forwarding failed"):
		e.Kind = SSHFailureTarget
	case strings.Contains(stderr, ": Permission denied ("), strings.Contains(stderr, "Too many authentication failures"):
		e.Kind = SSHFailureLogin
	}
	return
}

// lastLines is the end of what ssh printed on one line, without ssh's own
// framed warnings and without control characters.
func lastLines(stderr string) (s string) {
	var kept []string
	for line := range strings.Lines(stderr) {
		line = strings.Map(func(r rune) rune {
			if unicode.IsPrint(r) {
				return r
			}
			return -1
		}, line)
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "**") {
			kept = append(kept, line)
		}
	}
	s = strings.Join(kept[max(0, len(kept)-3):], " · ")
	if r := []rune(s); len(r) > detailMax {
		s = "…" + string(r[len(r)-detailMax:])
	}
	return
}

// tail keeps the last max bytes written to it.
type tail struct {
	max int
	mu  sync.Mutex
	b   []byte
}

func (inst *tail) Write(p []byte) (n int, err error) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.b = append(inst.b, p...)
	if over := len(inst.b) - inst.max; over > 0 {
		inst.b = append(inst.b[:0], inst.b[over:]...)
	}
	return len(p), nil
}

func (inst *tail) String() (s string) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return string(inst.b)
}
