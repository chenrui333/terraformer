// SPDX-License-Identifier: Apache-2.0

package isolation

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	loopback := net.Interface{Name: "lo", Flags: net.FlagUp | net.FlagLoopback}
	inside := []string{"HOME=/home/test", "TERRAFORMER_STATE_PROVIDER=aws"}
	for name, tc := range map[string]struct {
		interfaces  []net.Interface
		environment []string
		route       bool
		want        string
	}{
		"isolated":  {[]net.Interface{loopback}, inside, false, ""},
		"interface": {[]net.Interface{loopback, {Name: "eth0", Flags: net.FlagUp}}, inside, false, "eth0"},
		"down":      {[]net.Interface{loopback, {Name: "eth1"}}, inside, false, "eth1"},
		"variable":  {[]net.Interface{loopback}, append(inside, "DD_API_KEY=sentinel"), false, "DD_API_KEY"},
		"route":     {[]net.Interface{loopback}, inside, true, "route"},
	} {
		t.Run(name, func(t *testing.T) {
			err := check(tc.interfaces, tc.environment, func(string) bool { return tc.route })
			if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
			if err != nil && strings.Contains(err.Error(), "sentinel") {
				t.Errorf("shows a value: %v", err)
			}
		})
	}
}

// failure stands in for a test that Tools stops.
type failure struct {
	testing.TB
	message string
}

func (f *failure) Helper() {}
func (f *failure) Fatal(args ...any) {
	f.message = args[0].(error).Error()
	runtime.Goexit()
}
func (f *failure) Skip(args ...any) {
	f.message = "skipped: " + args[0].(string)
	runtime.Goexit()
}

func tools(names ...string) (found []string, message string) {
	test, done := &failure{}, make(chan struct{})
	go func() {
		defer close(done)
		found = Tools(test, names...)
	}()
	<-done
	return found, test.message
}

func TestTools(t *testing.T) {
	bin := t.TempDir()
	path := filepath.Join(bin, "terraform")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o700); err != nil { //nolint:gosec // a fake tool
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TF_BINARY", "")
	if found, message := tools("TF_BINARY"); found != nil || !strings.HasPrefix(message, "skipped") {
		t.Errorf("used a tool in PATH: %v, %q", found, message)
	}
	t.Setenv("TF_BINARY", path)
	t.Setenv("DD_API_KEY", "sentinel") // unsafe, wherever this test runs
	if found, message := tools("TF_BINARY"); found != nil || !strings.HasPrefix(message, "not isolated") {
		t.Errorf("used a tool without isolation: %v, %q", found, message)
	}
}

func TestCommandHidesTheParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".terraformrc"), []byte("sentinel"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("AWS_PROFILE", "sentinel")
	t.Setenv("TF_CLI_CONFIG_FILE", "sentinel")
	out, err := Command(t, t.TempDir(), "/bin/sh", "-c", `ls -A "$HOME"; env | cut -d= -f1`).CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range strings.Fields(string(out)) {
		if !slices.Contains([]string{"HOME", "PATH", "CHECKPOINT_DISABLE", "TF_IN_AUTOMATION", "PWD", "OLDPWD", "SHLVL", "_"}, name) {
			t.Errorf("the tool sees %s", name)
		}
	}
}

// TestInsideHarness runs only through go-test.sh, as test_run.py checks.
func TestInsideHarness(t *testing.T) {
	if err := Require(); err != nil {
		t.Skip(err)
	}
	if files, err := os.ReadDir(os.Getenv("HOME")); err != nil || len(files) != 0 {
		t.Errorf("HOME has %v, %v", files, err)
	}
	if listener, err := net.Listen("tcp", "127.0.0.1:0"); err != nil {
		t.Errorf("fake endpoints need loopback: %v", err)
	} else {
		defer listener.Close()
		if conn, err := net.Dial("tcp", listener.Addr().String()); err != nil {
			t.Error(err)
		} else {
			_ = conn.Close()
		}
	}
}
