// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

// The next import knows only its own folders. Its error must still have the
// command that works, or say what is missing.
func TestUnfinishedCommand(t *testing.T) {
	t.Chdir(t.TempDir())
	first, second, third := "it's first", "-second", filepath.Join(t.TempDir(), "third")
	command := `terraformer recover -- 'it'\''s first' -second`
	if runtime.GOOS == "windows" {
		command = `terraformer recover -- 'it''s first' '-second'`
	}
	for _, tc := range []struct {
		name    string
		crash   func(*testing.T)
		next    []string
		command string
		files   string
	}{
		{"before the record", func(t *testing.T) { crashStaging(t, []string{first, second}, "all staged") }, []string{first, second}, command, "files are as before"},
		{"while writing", func(t *testing.T) { crashWriting(t, first, second) }, []string{third, second, first}, command, "different imports"},
		{"only the first folder", func(t *testing.T) { crashWriting(t, first, second) }, []string{first}, command, "different imports"},
		{"another spelling", func(t *testing.T) { crashWriting(t, first, second) }, []string{"./" + second + "/", "./" + first}, command, "different imports"},
		{"without the first folder", func(t *testing.T) { crashWriting(t, first, second) }, []string{third, second}, "", "Its first folder was \"" + first},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.crash(t)
			next := batch(tc.next, "after")
			for name, err := range map[string]error{
				"inspect":   inspected(tc.next),
				"preflight": Preflight(t.Context(), next, nil),
				"publish":   Publish(t.Context(), next, nil),
			} {
				e, ok := errors.AsType[*UnfinishedError](err)
				if !ok || e.Live || e.Command() != tc.command || !strings.Contains(err.Error(), tc.command) || !strings.Contains(err.Error(), tc.files) {
					t.Errorf("%s: %v", name, err)
				}
			}
			if tc.files == "different imports" {
				if err := Recover(t.Context(), []string{first, "./" + second}, nil); err == nil || !strings.Contains(err.Error(), "same path") {
					t.Errorf("another spelling: %v", err)
				}
			}
			if err := Recover(t.Context(), []string{first, second}, nil); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func crashWriting(t *testing.T, paths ...string) {
	t.Helper()
	_, closeWriter := interruptPublication(t, nil, batch(paths, "after")...)
	closeWriter()
}

func inspected(paths []string) error {
	_, err := Inspect(paths, nil)
	return err
}

// A renamed folder keeps its journal, but the recorded name leads elsewhere.
func TestUnfinishedMovedFolder(t *testing.T) {
	t.Chdir(t.TempDir())
	crashWriting(t, "before")
	if err := os.Rename("before", "after"); err != nil {
		t.Fatal(err)
	}
	e, ok := errors.AsType[*UnfinishedError](inspected([]string{"after"}))
	if !ok || e.Command() != "" || !strings.Contains(e.Error(), `"before"`) {
		t.Errorf("got %v", e)
	}
}

// The name of the first folder is no proof that its journal is from the same
// import. A command for another import would undo the wrong one.
func TestUnfinishedUnrelatedLeader(t *testing.T) {
	t.Chdir(t.TempDir())
	crashWriting(t, "first", "second")
	if err := os.Rename("first", "moved"); err != nil {
		t.Fatal(err)
	}
	crashWriting(t, "first")
	e, ok := errors.AsType[*UnfinishedError](inspected([]string{"second", "first"}))
	if !ok || e.Command() != "" || !strings.Contains(e.Error(), "every folder of that import") {
		t.Errorf("got %v", e)
	}
	// Moving a member makes its recorded name wrong, too.
	crashWriting(t, "a", "b")
	if err := os.Rename("b", "c"); err != nil {
		t.Fatal(err)
	}
	if e, ok := errors.AsType[*UnfinishedError](inspected([]string{"c", "a"})); !ok || e.Command() != "" {
		t.Errorf("moved member: %v", e)
	}
}

// The status of an import depends on the type of this error. So a journal that
// cannot be read must have it, too, but no command.
func TestUnfinishedDamagedJournal(t *testing.T) {
	path := t.TempDir()
	crashWriting(t, path)
	if err := os.WriteFile(filepath.Join(path, intentFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{"inspect": inspected([]string{path}), "publish": Publish(t.Context(), batch([]string{path}, "after"), nil)} {
		if e, ok := errors.AsType[*UnfinishedError](err); !ok || e.Command() != "" || !strings.Contains(err.Error(), "by hand") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Someone can delete the lock file of a killed import.
func TestRecoverWithoutLock(t *testing.T) {
	for name, crash := range map[string]func(string){
		"empty journal": func(path string) {
			if err := os.Mkdir(filepath.Join(path, journal), 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"while writing": func(path string) {
			crashWriting(t, path)
			if err := os.Remove(filepath.Join(path, lockFile)); err != nil {
				t.Fatal(err)
			}
		},
	} {
		paths := []string{t.TempDir()}
		crash(paths[0])
		if _, ok := errors.AsType[*UnfinishedError](inspected(paths)); !ok {
			t.Errorf("%s: not found", name)
		}
		if err := Recover(t.Context(), paths, nil); err != nil || hasJournal(paths) || len(generated(t, paths)) != 0 {
			t.Errorf("%s: %v", name, err)
		}
		if err := Publish(t.Context(), batch(paths, "after"), nil); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// quotedWords has every name that a shell could change. An empty result means
// that there is no command.
var quotedWords = []struct{ word, posix, powershell string }{
	{"-second", "-second", "'-second'"},
	{"generated/aws/vpc/", "generated/aws/vpc/", "'generated/aws/vpc/'"},
	{"two words", "'two words'", "'two words'"},
	{"it's", `'it'\''s'`, "'it''s'"},
	{"$HOME $(id) `id`", "'$HOME $(id) `id`'", "'$HOME $(id) `id`'"},
	{"%PATH%!x^&|;<>", "'%PATH%!x^&|;<>'", "'%PATH%!x^&|;<>'"},
	{"project[1]*?{a,b}", "'project[1]*?{a,b}'", "'project[1]*?{a,b}'"},
	{"~", "'~'", "'~'"},
	{"=cat", "'=cat'", "'=cat'"},
	{"@name #1", "'@name #1'", "'@name #1'"},
	{"-a.b:c", "'-a.b:c'", "'-a.b:c'"},
	{"grün", "'grün'", "'grün'"},
	{`C:\out\vpc\`, `'C:\out\vpc\'`, `'C:\out\vpc\'`},
	{`C:\my out\`, `'C:\my out\'`, ""},
	{`say "hi"`, `'say "hi"'`, ""},
	{"it\u2019s", "'it\u2019s'", ""},
	{"two\nlines", "", ""},
	{"\x1b[31mred", "", ""},
	{"\xff", "", ""},
	{"", "", ""},
}

func TestShellQuote(t *testing.T) {
	var words, posix, powershell []string
	for _, tc := range quotedWords {
		for _, shell := range []struct {
			windows bool
			want    string
		}{{false, tc.posix}, {true, tc.powershell}} {
			got, ok := shellQuote(tc.word, shell.windows)
			if ok != (shell.want != "") || ok && got != shell.want {
				t.Errorf("%q, Windows %v: %s, %v", tc.word, shell.windows, got, ok)
			}
		}
		if runtime.GOOS == "windows" && tc.powershell != "" || runtime.GOOS != "windows" && tc.posix != "" {
			words, posix, powershell = append(words, tc.word), append(posix, tc.posix), append(powershell, tc.powershell)
		}
	}
	// Ask the real shells what a program gets.
	program := []string{os.Args[0], "-test.run=^TestShellArguments$", "--"}
	var shells [][]string
	if runtime.GOOS == "windows" {
		script := "$OutputEncoding = [Console]::OutputEncoding = [Text.Encoding]::UTF8; & '" + strings.ReplaceAll(program[0], "'", "''") + "' '" + program[1] + "' -- " + strings.Join(powershell, " ")
		var encoded []byte
		for _, unit := range utf16.Encode([]rune(script)) {
			encoded = binary.LittleEndian.AppendUint16(encoded, unit)
		}
		for _, name := range []string{"powershell", "pwsh"} {
			shells = append(shells, []string{name, "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(encoded)})
		}
	} else {
		script := "'" + program[0] + "' '" + program[1] + "' -- " + strings.Join(posix, " ")
		for _, name := range []string{"sh", "bash", "zsh"} {
			shells = append(shells, []string{name, "-c", script})
		}
	}
	for _, shell := range shells {
		if _, err := exec.LookPath(shell[0]); err != nil {
			t.Logf("no %s here", shell[0])
			continue
		}
		cmd := exec.Command(shell[0], shell[1:]...) // #nosec G204 G702 -- the shells above
		cmd.Env = append(childEnvironment(), "TERRAFORMER_TEST_ARGUMENTS=1")
		out, err := cmd.Output()
		var got []string
		if err != nil || json.NewDecoder(bytes.NewReader(out)).Decode(&got) != nil || !slices.Equal(got, words) {
			t.Errorf("%s: %v, got %q, want %q", shell[0], err, out, words)
		}
	}
}

func TestShellArguments(t *testing.T) {
	if os.Getenv("TERRAFORMER_TEST_ARGUMENTS") == "" {
		t.Skip("part of TestShellQuote")
	}
	if err := json.NewEncoder(os.Stdout).Encode(flag.Args()); err != nil {
		t.Fatal(err)
	}
}
