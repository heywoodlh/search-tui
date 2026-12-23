package login

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/heywoodlh/search-tui/internal/config"
)

// TestSaveRefreshesCredentialFile checks that a token_file the config points at
// is rewritten by :login, so the file and the auth file never disagree.
func TestSaveRefreshesCredentialFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SEARCH_TUI_AUTH", filepath.Join(dir, "auth.json"))
	tokFile := filepath.Join(dir, "kagi", "session-token")
	cfg, err := config.Parse("default_engine = \"kagi\"\n[engines.kagi]\ntoken_file = \"" + filepath.ToSlash(tokFile) + "\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(tokFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tokFile, []byte("stale-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	p, ok := Lookup("kagi")
	if !ok {
		t.Fatal("kagi provider missing")
	}
	written, err := Save(cfg, p, map[string]string{"token": "fresh-token"}, "me@example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(written) != 1 || !samePath(written[0], tokFile) {
		t.Errorf("written = %v, want [%s]", written, tokFile)
	}
	got, err := os.ReadFile(tokFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(got)) != "fresh-token" {
		t.Errorf("file = %q, want the fresh token", got)
	}
	info, err := os.Stat(tokFile)
	if err != nil {
		t.Fatal(err)
	}
	// Windows has no file modes; the product still asks for 0600.
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("mode = %o, want 600", perm)
		}
	}

	// The engine now reads the new value from the file as well as from auth.
	ec := cfg.EngineConfig("kagi")
	if v := ec.CredentialFile("token"); !samePath(v, tokFile) {
		t.Errorf("CredentialFile = %q", v)
	}
}

// TestSaveWithoutCredentialFileTouchesNoFile makes sure a config that does not
// name a file is left alone.
func TestSaveWithoutCredentialFileTouchesNoFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SEARCH_TUI_AUTH", filepath.Join(dir, "auth.json"))
	cfg, err := config.Parse("default_engine = \"kagi\"\n")
	if err != nil {
		t.Fatal(err)
	}
	p, _ := Lookup("kagi")
	written, err := Save(cfg, p, map[string]string{"token": "tok"}, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(written) != 0 {
		t.Errorf("written = %v, want nothing", written)
	}
	if _, err := os.Stat(filepath.Join(dir, "session-token")); !os.IsNotExist(err) {
		t.Errorf("unexpected file written: %v", err)
	}
}

// TestSaveWritesThroughSymlink keeps a dotfiles-style link intact.
func TestSaveWritesThroughSymlink(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SEARCH_TUI_AUTH", filepath.Join(dir, "auth.json"))
	target := filepath.Join(dir, "real-token")
	if err := os.WriteFile(target, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "token-link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse("[engines.kagi]\ntoken_file = \"" + filepath.ToSlash(link) + "\"\n")
	if err != nil {
		t.Fatal(err)
	}
	p, _ := Lookup("kagi")
	if _, err := Save(cfg, p, map[string]string{"token": "new-token"}, "", nil); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the symlink was replaced: %v %v", info, err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(got)) != "new-token" {
		t.Errorf("target = %q", got)
	}
}

// TestSaveKeepsTheLoginWhenTheFileIsUnwritable reports the file without
// throwing away the credential that was saved in the auth file.
func TestSaveKeepsTheLoginWhenTheFileIsUnwritable(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SEARCH_TUI_AUTH", filepath.Join(dir, "auth.json"))
	locked := filepath.Join(dir, "locked")
	if err := os.MkdirAll(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) }) //nolint:gosec // restore a temp dir for cleanup
	cfg, err := config.Parse("[engines.kagi]\ntoken_file = \"" + filepath.ToSlash(filepath.Join(locked, "tok")) + "\"\n")
	if err != nil {
		t.Fatal(err)
	}
	p, _ := Lookup("kagi")
	_, err = Save(cfg, p, map[string]string{"token": "kept"}, "", nil)
	if err == nil {
		t.Skip("running as a user who can write to a 0500 directory")
	}
	if !strings.Contains(err.Error(), "could not be updated") {
		t.Errorf("error = %v", err)
	}
	a, err := config.LoadAuth()
	if err != nil {
		t.Fatal(err)
	}
	if got := a.Providers["kagi"].Values["token"]; got != "kept" {
		t.Errorf("auth file lost the login: %q", got)
	}
}

// samePath compares two paths without caring about the separator the config
// happened to use: a Windows config with forward slashes names the same file.
func samePath(a, b string) bool {
	return filepath.ToSlash(a) == filepath.ToSlash(b)
}
