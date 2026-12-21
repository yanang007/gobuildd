package server

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/yanang007/gobuildd/envx"
	"github.com/yanang007/gobuildd/internal/conf"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

// InitEnvFile creates a private file from static defaults, leaving existing
// files untouched. A system service may need an explicit private cache.
func InitEnvFile(path string, service bool, cache string) error {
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
	if err = errors.Join(err, file.Close()); err != nil {
		os.Remove(path)
		return err
	}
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
