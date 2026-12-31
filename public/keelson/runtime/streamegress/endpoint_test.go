package streamegress

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseAddress(t *testing.T) {
	for raw, want := range map[string]address{
		"tcp://127.0.0.1:8089":                    {target: "127.0.0.1:8089"},
		"tcp://[::1]:8089/":                       {target: "[::1]:8089"},
		"tcp://localhost:8089":                    {target: "localhost:8089"},
		"ssh://lab/127.0.0.1:8089":                {sshHost: "lab", target: "127.0.0.1:8089"},
		"ssh://Lab_2/[::1]:8089":                  {sshHost: "Lab_2", target: "[::1]:8089"},
		"ssh://me@build.example:2222/inner:80":    {sshHost: "build.example", sshUser: "me", sshPort: "2222", target: "inner:80"},
		"ssh://me@[fe80::1]:2222/127.0.0.1:8089":  {sshHost: "fe80::1", sshUser: "me", sshPort: "2222", target: "127.0.0.1:8089"},
		"ssh://first.last@[fe80::1]/127.0.0.1:80": {sshHost: "fe80::1", sshUser: "first.last", target: "127.0.0.1:80"},
	} {
		a, err := parseAddress(raw)
		require.NoError(t, err, raw)
		assert.Equal(t, want, a, raw)
		again, err := parseAddress(a.String())
		require.NoError(t, err, "what a table shows reads again")
		assert.Equal(t, a, again, raw)
	}
}

func TestParseAddressRefuses(t *testing.T) {
	for _, raw := range []string{
		"", "lab", "127.0.0.1:8089", "http://127.0.0.1:8089", "ws://127.0.0.1:8089",
		"tcp://10.0.0.1:8089", "tcp://build.example:8089", "tcp://127.0.0.1", "tcp://127.0.0.1:0", "tcp://127.0.0.1:99999",
		"tcp://127.0.0.1:8089/x", "tcp://me@127.0.0.1:8089",
		"ssh://lab", "ssh://lab/", "ssh://lab/8089", "ssh://lab/:8089", "ssh://lab/127.0.0.1:x", "ssh:///127.0.0.1:8089",
		"ssh://lab/127.0.0.1:8089?x=1", "ssh://lab/127.0.0.1:8089#x", "ssh://lab:0/127.0.0.1:8089",
		// What ssh, or a command in its configuration, would read as more
		// than a name.
		"ssh://-oProxyCommand=x/127.0.0.1:8089", "ssh://-l@lab/127.0.0.1:8089", "ssh://$(x)/127.0.0.1:8089",
		"ssh://a%20b/127.0.0.1:8089", "ssh://a;b@lab/127.0.0.1:8089", "ssh://a%60b%60@lab/127.0.0.1:8089",
		"ssh://lab/-oX:8089", "ssh://lab/a%20b:8089",
	} {
		_, err := parseAddress(raw)
		assert.Error(t, err, raw)
	}
	for _, raw := range []string{"ssh://me:hunter2@lab/127.0.0.1:8089", "ssh://me:hunter2@lab:x/127.0.0.1:8089", "ssh://me:hun%zzter2@lab/x"} {
		a, err := parseAddress(raw)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "hun", "a password is not repeated")
		assert.Equal(t, address{}, a)
	}
}

func TestResolveSourcesListsWhatItCannotServe(t *testing.T) {
	eps := recordsOf(resolveSources([]SourceSpec{{Protocol: "screen", Description: "d", Resolve: func() []EndpointSpec {
		return ParseList(" lab=ssh://lab/127.0.0.1:8089\n near=tcp://127.0.0.1:9 lab=tcp://127.0.0.1:10 local=tcp://127.0.0.1:11 bare Up=tcp://127.0.0.1:12 ")
	}}}))
	type row struct {
		name, address string
		local, usable bool
	}
	var got []row
	for _, ep := range eps {
		got = append(got, row{ep.Name, ep.Address, ep.Local, ep.Error == ""})
	}
	assert.Equal(t, []row{
		{"local", "tcp://127.0.0.1", true, true},
		{"lab", "ssh://lab/127.0.0.1:8089", false, true},
		{"near", "tcp://127.0.0.1:9", true, true},
		{"lab", "", false, false},
		{"local", "", false, false},
		{"bare", "", false, false},
		{"Up", "", false, false},
	}, got)
}

func TestAddRefusesABadSource(t *testing.T) {
	resolve := func() []EndpointSpec { return nil }
	assert.Error(t, Add(SourceSpec{Protocol: "a.b", Resolve: resolve}))
	assert.Error(t, Add(SourceSpec{Protocol: "x"}))
}

func TestClassify(t *testing.T) {
	a := address{sshHost: "lab", sshUser: "me", sshPort: "2222", target: "127.0.0.1:8089"}
	for text, want := range map[string]SSHFailureE{
		"No ED25519 host key is known for lab and you have requested strict checking.\r\nHost key verification failed.\r\n": SSHFailureHostKeyUnknown,
		"@ WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!  @\r\nHost key verification failed.\r\n":                        SSHFailureHostKeyChanged,
		"me@lab: Permission denied (publickey).\r\n":                                                                        SSHFailureLogin,
		"channel 0: open failed: administratively prohibited: no\r\nstdio forwarding failed\r\n":                            SSHFailureForwardRefused,
		"channel 0: open failed: connect failed: Connection refused\r\nstdio forwarding failed\r\n":                         SSHFailureTarget,
		"ssh: Could not resolve hostname lab: Name or service not known\r\n":                                                SSHFailureOther,
		"": SSHFailureOther,
	} {
		e := classify(a, text)
		assert.Equal(t, want, e.Kind, text)
		assert.NotEmpty(t, e.Error())
	}
	assert.Contains(t, classify(a, "Host key verification failed.").Error(), "ssh -p 2222 me@lab", "the remedy can be copied")
	assert.Equal(t, "ssh ended: [31mb · c", classify(a, "** WARNING: framed\n\x1b[31mb\r\n\nc\n").Error(), "no control characters, no framed warnings")
	long := make([]byte, 5000)
	for i := range long {
		long[i] = 'x'
	}
	assert.LessOrEqual(t, len([]rune(classify(a, string(long)).Detail)), detailMax+1)
}

func TestTailKeepsTheEnd(t *testing.T) {
	tl := &tail{max: 4}
	for _, s := range []string{"ab", "cdef", "g"} {
		n, err := tl.Write([]byte(s))
		require.NoError(t, err)
		assert.Equal(t, len(s), n)
	}
	assert.Equal(t, "defg", tl.String())
}
