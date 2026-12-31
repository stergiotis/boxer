// Package sshfixture is a small SSH server on loopback and an ssh command that
// knows only it, for tests of what [streamegress] does over SSH. Keys are made
// per test; the person's SSH configuration, agent and known hosts are not read.
package sshfixture

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/stergiotis/boxer/public/extbin"
	"github.com/stergiotis/boxer/public/net/loopback"
	"github.com/stergiotis/boxer/public/observability/eh"
)

const user = "fixture"

// Server forwards connections and does nothing else.
type Server struct {
	addr       string
	dir        string
	knownHosts string

	mu       sync.Mutex
	refuse   bool
	prohibit bool
	forwards int
	conns    map[net.Conn]struct{}
}

// Start runs a server until the test ends, for a test that hands
// [Server.Command] to a process of its own. It skips the test where no ssh is
// installed.
func Start(t testing.TB) (inst *Server) {
	t.Helper()
	bin, ok := extbin.Ssh.Resolve()
	if !ok {
		t.Skip("no ssh client is installed")
	}
	inst = &Server{dir: t.TempDir(), conns: map[net.Conn]struct{}{}}
	hostSigner, _ := newKey(t)
	clientSigner, clientPEM := newKey(t)
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		inst.mu.Lock()
		defer inst.mu.Unlock()
		if inst.refuse || !bytes.Equal(key.Marshal(), clientSigner.PublicKey().Marshal()) {
			return nil, eh.Errorf("unknown key")
		}
		return nil, nil
	}}
	cfg.AddHostKey(hostSigner)
	ln, err := loopback.Gate{Name: "sshfixture", LoopbackOnly: true}.Listen(t.Context(), "127.0.0.1:0")
	must(t, err)
	inst.addr = ln.Addr().String()
	var wg sync.WaitGroup
	wg.Go(func() { inst.accept(ln, cfg, &wg) })
	t.Cleanup(func() {
		_ = ln.Close()
		inst.DropConnections()
		wg.Wait()
	})

	_, port, _ := net.SplitHostPort(inst.addr)
	inst.knownHosts = "[127.0.0.1]:" + port + " " + string(ssh.MarshalAuthorizedKey(hostSigner.PublicKey()))
	inst.write(t, "id", clientPEM, 0o600)
	inst.write(t, "known_hosts", []byte(inst.knownHosts), 0o600)
	script := fmt.Sprintf("#!/bin/sh\nexec '%s' -F none -i '%s' -o IdentitiesOnly=yes -o IdentityAgent=none -o UserKnownHostsFile='%s' -o GlobalKnownHostsFile=/dev/null \"$@\"\n",
		bin, filepath.Join(inst.dir, "id"), filepath.Join(inst.dir, "known_hosts"))
	inst.write(t, "ssh", []byte(script), 0o700)
	return inst
}

// StartHere is [Start] for a test whose own process runs ssh. Such tests
// cannot run in parallel.
func StartHere(t testing.TB) (inst *Server) {
	t.Helper()
	t.Setenv(extbin.SshBin.Spec().Name, "") // refuses a parallel test
	inst = Start(t)
	extbin.SshBin.Override(inst.Command())
	t.Cleanup(extbin.SshBin.ClearOverride)
	return inst
}

// Command is the ssh command that reaches the server, for BOXER_SSH_BIN.
func (inst *Server) Command() (path string) { return filepath.Join(inst.dir, "ssh") }

// URL is the endpoint address of target behind the server.
func (inst *Server) URL(target string) (u string) {
	return "ssh://" + user + "@" + inst.addr + "/" + target
}

// Marker is part of the command line of every ssh the fixture starts and of
// no other.
func (inst *Server) Marker() (s string) { return inst.dir }

// ForgetHost empties the known hosts of the ssh command.
func (inst *Server) ForgetHost(t testing.TB) { inst.write(t, "known_hosts", nil, 0o600) }

// MistakeHost puts another key on record for the server.
func (inst *Server) MistakeHost(t testing.TB) {
	other, _ := newKey(t)
	_, port, _ := net.SplitHostPort(inst.addr)
	inst.write(t, "known_hosts", []byte("[127.0.0.1]:"+port+" "+string(ssh.MarshalAuthorizedKey(other.PublicKey()))), 0o600)
}

// RefuseLogin makes the server accept no key.
func (inst *Server) RefuseLogin() {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.refuse = true
}

// ProhibitForwards makes the server refuse every forward.
func (inst *Server) ProhibitForwards() {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.prohibit = true
}

// Forwards counts the connections forwarded so far.
func (inst *Server) Forwards() (n int) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	return inst.forwards
}

// DropConnections ends every connection to the server, as a network does.
func (inst *Server) DropConnections() {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	for c := range inst.conns {
		_ = c.Close()
	}
}

func (inst *Server) accept(ln net.Listener, cfg *ssh.ServerConfig, wg *sync.WaitGroup) {
	for {
		nc, err := ln.Accept()
		if err != nil {
			return
		}
		inst.mu.Lock()
		inst.conns[nc] = struct{}{}
		inst.mu.Unlock()
		wg.Go(func() {
			defer func() {
				_ = nc.Close()
				inst.mu.Lock()
				delete(inst.conns, nc)
				inst.mu.Unlock()
			}()
			_, chans, reqs, err := ssh.NewServerConn(nc, cfg)
			if err != nil {
				return
			}
			go ssh.DiscardRequests(reqs)
			for nch := range chans {
				inst.forward(nch)
			}
		})
	}
}

// forward serves one direct-tcpip channel (RFC 4254 §7.2).
func (inst *Server) forward(nch ssh.NewChannel) {
	var to struct {
		Host       string
		Port       uint32
		OriginHost string
		OriginPort uint32
	}
	if nch.ChannelType() != "direct-tcpip" || ssh.Unmarshal(nch.ExtraData(), &to) != nil {
		_ = nch.Reject(ssh.UnknownChannelType, "only forwards")
		return
	}
	inst.mu.Lock()
	prohibit := inst.prohibit
	inst.mu.Unlock()
	if prohibit {
		_ = nch.Reject(ssh.Prohibited, "forwards are off")
		return
	}
	far, err := net.Dial("tcp", net.JoinHostPort(to.Host, strconv.Itoa(int(to.Port))))
	if err != nil {
		_ = nch.Reject(ssh.ConnectionFailed, err.Error())
		return
	}
	ch, reqs, err := nch.Accept()
	if err != nil {
		_ = far.Close()
		return
	}
	inst.mu.Lock()
	inst.forwards++
	inst.mu.Unlock()
	go ssh.DiscardRequests(reqs)
	go func() {
		_, _ = io.Copy(far, ch)
		_ = far.Close()
	}()
	go func() {
		_, _ = io.Copy(ch, far)
		_ = ch.Close()
	}()
}

func (inst *Server) write(t testing.TB, name string, b []byte, mode os.FileMode) {
	t.Helper()
	must(t, os.WriteFile(filepath.Join(inst.dir, name), b, mode))
}

func newKey(t testing.TB) (signer ssh.Signer, private []byte) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	signer, err = ssh.NewSignerFromKey(key)
	must(t, err)
	block, err := ssh.MarshalPrivateKey(key, "")
	must(t, err)
	return signer, pem.EncodeToMemory(block)
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
