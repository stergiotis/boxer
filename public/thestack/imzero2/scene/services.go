package scene

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/stergiotis/boxer/public/extbin"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// services.go is the registry of helpers a scene may name (ADR-0248 §SD6).
// A scene document names a service; it cannot say what to run. That is the
// difference between a scene and a shell script, and it is deliberate.

type service struct {
	name   string
	cmd    *exec.Cmd
	exited chan struct{}
	export map[string]string
	// session is a service that is a host of its own; it has no cmd.
	session *Session
}

func (inst *service) stop() {
	if inst.session != nil {
		_ = inst.session.Close()
		inst.session = nil
	}
	if inst.cmd != nil {
		select {
		case <-inst.exited:
		default:
			terminateGroup(inst.cmd)
			select {
			case <-inst.exited:
			case <-time.After(5 * time.Second):
				killGroup(inst.cmd)
				<-inst.exited
			}
		}
		inst.cmd = nil
	}
}

// ServiceTileStub serves generated map tiles from loopback, so a map scene
// needs no network and captures the same pixels every run.
const ServiceTileStub = "tilestub"

// ServiceRemoteHost is a second headless host on loopback, for the scene of a
// window that watches one. It shows the hello app, and nobody is connected to
// it when the scene starts.
const ServiceRemoteHost = "remotehost"

func startService(name string, opts Options) (svc *service, err error) {
	switch name {
	case ServiceTileStub:
		return startTileStub(opts)
	case ServiceRemoteHost:
		return startRemoteHost(opts)
	default:
		return nil, eb.Build().Str("service", name).Errorf("unknown scene service (known: " + ServiceTileStub + ", " + ServiceRemoteHost + ")")
	}
}

type limitedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rem := b.max - b.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			_, _ = b.buf.Write(p[:rem])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(b.buf.String())
}

// startRemoteHost launches the host the way a scene's own host is launched.
// VP9, because more builds of ffmpeg both encode and decode it than the
// others.
func startRemoteHost(opts Options) (svc *service, err error) {
	name := opts.Name + "-remote"
	session, err := Launch(Spec{
		Launch: "hello",
		Size:   "800x500",
		Env:    map[string]string{"IMZERO2_HEADLESS_CODEC": "vp9"},
	}, Options{
		Name: name, OutDir: filepath.Join(opts.OutDir, name),
		HostBinary: opts.HostBinary, RepoRoot: opts.RepoRoot, HostDir: opts.HostDir, ClientBinary: opts.ClientBinary,
		Timeout: opts.Timeout, Logger: opts.Logger, Ctx: opts.Ctx,
	})
	if err != nil {
		return nil, eb.Build().Errorf("unable to start the remote host: %w", err)
	}
	// The driver connection proved that the host answers; nothing reads it
	// from here on, and it would hold the active place.
	_ = session.Client.Close()
	return &service{name: ServiceRemoteHost, session: session, export: map[string]string{
		"BOXER_REMOTEVIEW_ADDRESS": strings.TrimSuffix(strings.TrimPrefix(session.URL, "ws://"), "/"),
	}}, nil
}

func startTileStub(opts Options) (svc *service, err error) {
	script := filepath.Join(opts.RepoRoot, "scripts", "dev", "tile-stub-server.py")
	cmd, err := extbin.Python3.Command(context.Background(), extbin.Opts{}, script, "0")
	if err != nil {
		return nil, err
	}
	ownGroup(cmd)
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, eb.Build().Errorf("unable to pipe the tile stub: %w", err)
	}
	cmd.Stdout = pw
	stderr := &limitedBuffer{max: 8 << 10}
	cmd.Stderr = stderr
	if err = cmd.Start(); err != nil {
		_ = pr.Close()
		_ = pw.Close()
		return nil, eb.Build().Str("script", script).Errorf("unable to start the tile stub: %w", err)
	}
	_ = pw.Close()
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	svc = &service{name: ServiceTileStub, cmd: cmd, exited: exited}
	ready := make(chan string, 1)
	go func() {
		defer func() { _ = pr.Close() }()
		sc := bufio.NewScanner(pr)
		for sc.Scan() {
			if port, ok := strings.CutPrefix(sc.Text(), "ready "); ok {
				ready <- strings.TrimSpace(port)
				break
			}
		}
		close(ready)
		// Keep draining so the server never blocks on a full pipe.
		for sc.Scan() {
		}
	}()
	select {
	case port := <-ready:
		if port == "" {
			svc.stop()
			return nil, eb.Build().Str("stderr", stderr.String()).Errorf("the tile stub exited without announcing a port")
		}
		svc.export = map[string]string{"BOXER_MAP_TILE_URL": "http://127.0.0.1:" + port + "/{z}/{x}/{y}.png"}
		return svc, nil
	case <-opts.ctx().Done():
		svc.stop()
		return nil, opts.ctx().Err()
	case <-time.After(15 * time.Second):
		svc.stop()
		return nil, eb.Build().Str("stderr", stderr.String()).Errorf("the tile stub did not announce a port")
	}
}
