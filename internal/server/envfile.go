package server

import (
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"time"

	"github.com/joho/godotenv"

	"github.com/yanang007/gobuildd/envx"
	"github.com/yanang007/gobuildd/internal/conf"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

// InitEnvFile creates a private file from static defaults, leaving existing
// files untouched. A system service may need an explicit private cache.
func InitEnvFile(path string, service bool, cache string) error {
	return initFile(path, service, cache, -1)
}

// InitServiceFile grants a Unix service account access only to a newly created file.
func InitServiceFile(path, cache string, uid int) error {
	return initFile(path, true, cache, uid)
}

func initFile(path string, service bool, cache string, uid int) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	cfg := DefaultConfig()
	if service {
		cfg.Addr = "127.0.0.1:8080"
		cfg.Dir = cache
	}
	var out strings.Builder
	out.WriteString("# Process variables override this file. Use 1 to enable switches. Single-quote literal dollar signs.\n")
	v := reflect.ValueOf(cfg)
	for _, f := range reflect.VisibleFields(v.Type()) {
		key, _, _ := strings.Cut(f.Tag.Get("env"), ",")
		if !strings.HasPrefix(key, "GOBUILDD_") {
			continue
		}
		prefix := "# "
		if key == "GOBUILDD_ADDR" || key == "GOBUILDD_DIR" && cfg.Dir != "" {
			prefix = ""
		}
		fmt.Fprintf(&out, "\n# %s\n%s%s=%s\n", f.Tag.Get("envDescription"), prefix, key, settingText(v.FieldByIndex(f.Index)))
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = file.WriteString(out.String())
	if err == nil && uid >= 0 {
		err = file.Chown(uid, -1)
	}
	if err = errors.Join(err, file.Close()); err != nil {
		os.Remove(path)
		return err
	}
	log.Printf("gobuildd-server: initialized configuration at %s", path)
	return nil
}

func settingText(v reflect.Value) string {
	switch x := v.Interface().(type) {
	case envx.Flag:
		if x {
			return "1"
		}
		return "0"
	case envx.Duration:
		return time.Duration(x).String()
	case conf.KindSet:
		return gocache.Set(x).String()
	case TraceSkip:
		var names []string
		if x.cache {
			names = append(names, "cache")
		}
		if x.exec {
			names = append(names, "exec")
		}
		return strings.Join(names, ",")
	case string:
		if strings.ContainsAny(x, " #$\\") {
			return "'" + x + "'"
		}
	}
	if v.IsZero() {
		return ""
	}
	return fmt.Sprint(v.Interface())
}

// SystemDir is the machine-wide configuration directory.
func SystemDir() string {
	switch runtime.GOOS {
	case "windows":
		root := os.Getenv("ProgramData")
		if root == "" {
			root = `C:\ProgramData`
		}
		return filepath.Join(root, "gobuildd")
	case "darwin":
		return "/Library/Application Support/gobuildd"
	default:
		return "/etc/gobuildd"
	}
}

// EnvPath pins explicit paths before considering defaults. Foreground
// processes can fall back to an existing system configuration.
func EnvPath(path string, system, foreground bool) (string, error) {
	if path == "" {
		path = os.Getenv("GOBUILDD_ENV_FILE")
	}
	if path != "" {
		return filepath.Abs(path)
	}
	machine := filepath.Join(SystemDir(), "server.env")
	if system {
		return machine, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		if foreground {
			if _, statErr := os.Stat(machine); !errors.Is(statErr, os.ErrNotExist) {
				return machine, nil
			}
			log.Printf("gobuildd-server: WARNING: no user configuration directory: %v; using environment defaults", err)
			return "", nil
		}
		return "", err
	}
	path = filepath.Join(dir, "gobuildd", "server.env")
	if foreground {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			if _, err := os.Stat(machine); !errors.Is(err, os.ErrNotExist) {
				return machine, nil
			}
		}
	}
	return filepath.Abs(path)
}

// ReadEnvFile omits parse details because godotenv includes raw input in errors.
func ReadEnvFile(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	values, err := godotenv.UnmarshalBytes(data)
	if err != nil {
		return nil, fmt.Errorf("invalid dotenv syntax in %s", path)
	}
	if runtime.GOOS == "windows" {
		folded := make(map[string]string, len(values))
		for key, val := range values {
			key = strings.ToUpper(key)
			if _, exists := folded[key]; exists {
				return nil, fmt.Errorf("duplicate case-insensitive key in %s", path)
			}
			folded[key] = val
		}
		return folded, nil
	}
	return values, nil
}

// LoadEnvFile runs once at process startup, before the SDK and server read
// the environment. A registered service must use its installed file.
func LoadEnvFile(path string, service bool) error {
	path, err := EnvPath(path, false, !service)
	if err != nil {
		return err
	}
	if path == "" {
		return nil
	}
	if _, err := os.Stat(path); !service && errors.Is(err, os.ErrNotExist) {
		if err := InitEnvFile(path, false, ""); err != nil {
			log.Printf("gobuildd-server: WARNING: cannot initialize %s: %v; continuing with environment defaults", path, err)
			return nil
		}
	}
	values, err := ReadEnvFile(path)
	if err != nil {
		return err
	}
	for k := range values {
		if _, set := os.LookupEnv(k); set {
			delete(values, k)
		}
	}
	// Validate file inputs before handing them to components that echo bad values.
	if _, err := parseSettings(path, values); err != nil {
		return err
	}
	for k, v := range values {
		if err := os.Setenv(k, v); err != nil {
			return fmt.Errorf("invalid environment entry in %s", path)
		}
	}
	log.Printf("gobuildd-server: using configuration at %s", path)
	return nil
}

// ValidateEnvFile checks the persisted settings without adopting them into
// the installer's environment or touching the service account's GOCACHE.
func ValidateEnvFile(path string) error {
	values, err := ReadEnvFile(path)
	if err != nil {
		return err
	}
	cfg, err := parseSettings(path, values)
	if err != nil {
		return err
	}
	if _, err := net.ResolveTCPAddr("tcp", cfg.Addr); err != nil {
		return fmt.Errorf("invalid GOBUILDD_ADDR in %s", path)
	}
	if cfg.Shared && cfg.Dir != "" {
		if err := gocache.CheckREADME(cfg.Dir); err != nil {
			return fmt.Errorf("GOBUILDD_DIR in %s must be an initialized GOCACHE", path)
		}
	}
	if cfg.Exec {
		if err := cfg.resolveExec(runtime.NumCPU(), ""); err != nil {
			return fmt.Errorf("inconsistent executor settings in %s", path)
		}
	}
	return nil
}

func parseSettings(path string, values map[string]string) (Config, error) {
	cfg := DefaultConfig()
	if _, err := tracingEnabled(values["OTEL_TRACES_EXPORTER"]); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	if err := envx.ParseMap(&cfg, values); err != nil {
		key, _, _ := strings.Cut(err.Error(), " ")
		if _, ok := values[key]; !ok {
			key = "setting"
		}
		return cfg, fmt.Errorf("invalid %s in %s", key, path)
	}
	return cfg, nil
}
