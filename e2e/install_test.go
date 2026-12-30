package e2e_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Serve a release locally so the installer sees the same URLs, archive
// layout and checksums as it would on GitHub.
func releaseMirror(t *testing.T, version, bin string, data []byte) string {
	t.Helper()
	return mirrorWithChecksums(t, version, bin, data, "")
}

func mirrorWithChecksums(t *testing.T, version, bin string, data []byte, override string) string {
	t.Helper()
	var buf bytes.Buffer
	name := fmt.Sprintf("%s_%s_%s_%s", bin, version, runtime.GOOS, runtime.GOARCH)
	if runtime.GOOS == "windows" {
		name += ".zip"
		z := zip.NewWriter(&buf)
		f, err := z.CreateHeader(&zip.FileHeader{Name: bin + ".exe"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
	} else {
		name += ".tar.gz"
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		if err := tw.WriteHeader(&tar.Header{Name: bin, Size: int64(len(data)), Mode: 0755}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
	}

	mux := http.NewServeMux()
	tag := "/releases/tag/v" + version
	mux.Handle("/releases/latest", http.RedirectHandler(tag, http.StatusFound))
	mux.HandleFunc(tag, func(http.ResponseWriter, *http.Request) {})
	base := "/releases/download/v" + version + "/"
	mux.HandleFunc(base+name, func(w http.ResponseWriter, r *http.Request) {
		w.Write(buf.Bytes())
	})
	mux.HandleFunc(base+"checksums.txt", func(w http.ResponseWriter, r *http.Request) {
		if override != "" {
			fmt.Fprint(w, strings.ReplaceAll(override, "ARCHIVE", name))
			return
		}
		fmt.Fprintf(w, "%x  %s\n", sha256.Sum256(buf.Bytes()), name)
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s.URL
}

func installPowerShell(shell, script string) *exec.Cmd {
	return exec.Command(shell, "-NoProfile", "-NonInteractive", "-Command", script)
}

func installer(t *testing.T, dir, url string, env ...string) *exec.Cmd {
	t.Helper()
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = installPowerShell("powershell.exe",
			"Invoke-Expression (Get-Content -Raw ../install.ps1 -ErrorAction Stop)")
	case "linux", "darwin":
		cmd = exec.Command("sh", "../install.sh")
	default:
		t.Skip("no installer for " + runtime.GOOS)
	}
	cmd.Env = append(withoutEnv("PSModulePath", "VERSION", "SERVER", "NO_MODIFY_PATH"), "GITHUB_URL="+url, "INSTALL_DIR="+dir)
	cmd.Env = append(cmd.Env, env...)
	return cmd
}

func install(t *testing.T, dir, url string, env ...string) string {
	t.Helper()
	out, err := installer(t, dir, url, env...).CombinedOutput()
	if err != nil {
		t.Fatalf("installer: %v\n%s", err, out)
	}
	return string(out)
}

func TestInstallServer(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "custom bin")
	data := []byte("server")
	out := install(t, dir, releaseMirror(t, "1.2.3", "gobuildd-server", data), "SERVER=1")
	server := filepath.Join(dir, filepath.Base(serverBin))
	if got, err := os.ReadFile(server); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("server %q: %v", got, err)
	}
	for _, s := range []string{server, "v1.2.3", "https://github.com/yanang007/gobuildd"} {
		if !strings.Contains(out, s) {
			t.Errorf("missing %q in %s", s, out)
		}
	}
	if strings.Contains(out, "GOFLAGS") || strings.Contains(out, "GOCACHEPROG") {
		t.Errorf("server printed client settings: %s", out)
	}
}

func checkInstalledClient(t *testing.T, dir string, want []byte) {
	t.Helper()
	paths := []string{filepath.Join(dir, filepath.Base(gobuilddBin))}
	if runtime.GOOS == "windows" {
		paths = append(paths, filepath.Join(dir, "gobuildd-mock", "compile.exe"))
	} else if _, err := os.Stat(filepath.Join(dir, "gobuildd-mock")); !os.IsNotExist(err) {
		t.Fatal("unexpected mock directory")
	}
	for _, path := range paths {
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("client %q does not match the expected release (read error: %v)", path, err)
		}
	}
}

func clientSetup(out string) string {
	var commands []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "$env:GO") || strings.HasPrefix(line, "export GO") {
			commands = append(commands, line)
		}
	}
	return strings.Join(commands, "\n")
}

func TestInstallClient(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "custom bin")
	data, err := os.ReadFile(gobuilddBin)
	if err != nil {
		t.Fatal(err)
	}
	out := install(t, dir, releaseMirror(t, "0.12.0", "gobuildd", data), "VERSION=0.12.0")
	exe := filepath.Join(dir, filepath.Base(gobuilddBin))
	checkInstalledClient(t, dir, data)
	wrapper := " toolexec"
	if runtime.GOOS == "windows" {
		wrapper = filepath.Join(dir, "gobuildd-mock", "compile.exe")
	}
	setup := clientSetup(out)
	for _, s := range []string{"GOCACHEPROG", exe, "prog", "GOFLAGS", "-trimpath", "-toolexec=", wrapper} {
		if !strings.Contains(setup, s) {
			t.Fatalf("missing %q in setup: %s", s, out)
		}
	}
	buildWithSetup(t, setup)
}

func TestInstallWindowsDefaultSettings(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows PowerShell settings")
	}
	data, err := os.ReadFile(gobuilddBin)
	if err != nil {
		t.Fatal(err)
	}
	url := releaseMirror(t, "0.12.0", "gobuildd", data)
	for _, name := range []string{"Local", "Local Data"} {
		t.Run(name, func(t *testing.T) {
			local := filepath.Join(t.TempDir(), name)
			t.Setenv("LOCALAPPDATA", local)
			dir := filepath.Join(local, `Programs\gobuildd\bin`)
			t.Setenv("PATH", dir+";"+os.Getenv("PATH"))
			out := install(t, "", url, "VERSION=0.12.0", "NO_MODIFY_PATH=1")
			const wrapper = `$env:LOCALAPPDATA\Programs\gobuildd\bin\gobuildd-mock\compile.exe`
			setup := clientSetup(out)
			if !strings.Contains(setup, `$env:GOCACHEPROG="gobuildd prog"`) || !strings.Contains(setup, wrapper) {
				t.Fatalf("unexpected setup: %s", out)
			}
			if !strings.ContainsAny(local, " \t") && !strings.Contains(setup, `$env:GOFLAGS="-trimpath -toolexec=`+wrapper+`"`) {
				t.Fatalf("unexpected GOFLAGS: %s", setup)
			}
			buildWithSetup(t, setup)
		})
	}
}

func buildWithSetup(t *testing.T, setup string) {
	t.Helper()
	buildScript := setup + "\ngo build -o out tiny.go"
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = installPowerShell("powershell.exe", buildScript+"\nexit $LASTEXITCODE")
	} else {
		cmd = exec.Command("sh", "-ec", buildScript)
	}
	cmd.Dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(cmd.Dir, "tiny.go"), []byte("package tiny\nconst X = 1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	cmd.Env = append(withoutEnv("GOCACHEPROG", "GOFLAGS", "GOBUILDD_URL", "GOBUILDD_QUIET", "GOBUILDD_SHARE", "GOBUILDD_TRACE"), "GOWORK=off", "GOBUILDD_DIR="+t.TempDir(), "GOCACHE="+t.TempDir())
	build, err := cmd.CombinedOutput()
	if err != nil || !bytes.Contains(build, []byte("gobuildd: get=")) {
		t.Fatalf("build with %s: %v\n%s", setup, err, build)
	}
}

func TestInstallWindowsPath(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows PATH")
	}
	url := releaseMirror(t, "1.0.0", "gobuildd-server", []byte("server"))
	// Substitute an in-memory user registry value. The process PATH is real.
	const script = `
$ErrorActionPreference = 'Stop'
class UserEnvironment {
    [string] $Path = '%USERPROFILE%\bin'
    [string] GetValue($name, $fallback, $options) {
        if ($options -ne 'DoNotExpandEnvironmentNames') { throw 'expanded user PATH' }
        return $this.Path
    }
    [string] GetValueKind($name) { return 'ExpandString' }
}
$user = [UserEnvironment]::new()
function Get-Item($LiteralPath) {
    if ($LiteralPath -ne 'HKCU:\Environment') { throw 'unexpected registry read' }
    return $user
}
function Set-ItemProperty($LiteralPath, $Name, $Value, $Type) {
    if ($LiteralPath -ne 'HKCU:\Environment' -or $Name -ne 'Path' -or $Type -ne 'ExpandString') { throw 'unexpected registry write' }
    $user.Path = $Value
}
$original = $env:Path.TrimEnd(';')
$env:Path = $original
$installer = Get-Content -Raw ../install.ps1
$dir = Join-Path $env:LOCALAPPDATA 'Programs\gobuildd\bin'
$env:NO_MODIFY_PATH = '1'
$out = Invoke-Expression $installer
if ($env:Path -ne $original -or $user.Path -ne '%USERPROFILE%\bin' -or !($out -match 'to PATH:')) { throw 'opt-out' }
$env:NO_MODIFY_PATH = $null
$env:INSTALL_DIR = Join-Path $env:LOCALAPPDATA 'custom'
$out = Invoke-Expression $installer
if ($env:Path -ne $original -or $user.Path -ne '%USERPROFILE%\bin' -or !($out -match 'to PATH:')) { throw 'custom directory' }
$env:INSTALL_DIR = $null
Invoke-Expression $installer
Invoke-Expression $installer
if ($env:Path -ne "$original;$dir" -or $user.Path -ne "%USERPROFILE%\bin;$dir") { throw 'unexpected PATH on reinstall' }
$user.Path = '%LOCALAPPDATA%\Programs\gobuildd\bin\'
Invoke-Expression $installer
if ($user.Path -ne '%LOCALAPPDATA%\Programs\gobuildd\bin\') { throw 'duplicated expandable entry' }
`
	for _, shell := range []string{"powershell.exe", "pwsh.exe"} {
		t.Run(shell, func(t *testing.T) {
			if _, err := exec.LookPath(shell); err != nil {
				t.Skip(err)
			}
			cmd := installPowerShell(shell, script)
			cmd.Env = append(withoutEnv("PSModulePath", "INSTALL_DIR", "VERSION"), "SERVER=1", "GITHUB_URL="+url, "LOCALAPPDATA="+t.TempDir())
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("PATH test: %v\n%s", err, out)
			}
		})
	}
}

func TestInstallUpgrade(t *testing.T) {
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		out := install(t, dir, releaseMirror(t, "0.12.0-rc.1", "gobuildd", []byte("legacy")), "VERSION=v0.12.0-rc.1")
		if strings.Contains(out, "-toolexec") || !strings.Contains(out, "v0.12.0") {
			t.Fatalf("bad legacy guidance: %s", out)
		}
	}
	install(t, dir, releaseMirror(t, "1.0.0", "gobuildd", []byte("old")), "SERVER=0")
	for _, entry := range []string{"ARCHIVE.bak", "ARCHIVE"} {
		url := mirrorWithChecksums(t, "1.0.1", "gobuildd", []byte("bad"), strings.Repeat("0", 64)+"  "+entry+"\n")
		if out, err := installer(t, dir, url).CombinedOutput(); err == nil || !strings.Contains(strings.ToLower(string(out)), "checksum") {
			t.Fatalf("bad checksum: %v\n%s", err, out)
		}
		checkInstalledClient(t, dir, []byte("old"))
	}
	install(t, dir, releaseMirror(t, "1.0.2", "gobuildd", []byte("new")), "VERSION=v1.0.2")
	checkInstalledClient(t, dir, []byte("new"))
	install(t, dir, releaseMirror(t, "1.0.3", "gobuildd-server", []byte("server")), "SERVER=1")
	checkInstalledClient(t, dir, []byte("new"))
}
