package dispatch

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// Layout of the input root (ADR 0010). Every path in a dispatched action is
// relative to it, with "/" separators.
//
//	src/<i>/...      files under the i-th -trimpath prefix
//	deps/<n>/<base>  archives named by importcfg packagefile entries
//	importcfg        the rewritten importcfg
//	out/<base>       the files compile writes
const (
	dirSrc  = "src"
	dirDeps = "deps"
	dirOut  = "out"
)

// valueFlags are the compile flags whose values carry no path and pass
// through unchanged. Any other flag with a value makes a compile
// non-dispatchable in v1, so a path the client cannot map never reaches the
// executor.
var valueFlags = map[string]bool{
	"-p": true, "-lang": true, "-buildid": true, "-goversion": true, "-c": true,
	"-d": true, "-spectre": true, "-gendwarfinl": true, "-importmap": true,
	"-installsuffix": true,
	// optional-value booleans passed as -name=value
	"-complete": true, "-nolocalimports": true, "-pack": true, "-std": true,
	"-dwarf": true, "-race": true, "-msan": true, "-asan": true, "-shared": true,
	"-dynlink": true, "-linkshared": true, "-e": true, "-l": true, "-N": true,
	"-S": true, "-w": true, "-W": true, "-wb": true, "-smallframes": true,
	"-clobberdead": true, "-clobberdeadreg": true, "-dwarflocationlists": true,
	"-dwarfbasentries": true, "-errorurl": true, "-h": true, "-m": true,
	"-t": true, "-v": true,
}

// blob is one input's content source: a local file, or bytes the client
// generated (a rewritten importcfg).
type blob struct {
	local string // local file path; empty when data holds the content
	data  []byte
	size  int64
}

// dispatchPlan is one compile mapped onto the input root.
type dispatchPlan struct {
	action  executor.Action
	blobs   map[string]blob   // digest hex -> content source
	outputs map[string]string // remote output path -> local path
	sources []sourceMap       // for rewriting compile output, longest remote first
}

type sourceMap struct{ remote, local string }

// plan maps a compile invocation's arguments onto the input root. It fails
// with a reason the caller records as the fallback reason when the compile
// cannot be dispatched.
func plan(args []string) (*dispatchPlan, error) {
	c, err := toolexec.ParseCompile(args)
	if err != nil {
		return nil, err
	}
	p := &dispatchPlan{blobs: map[string]blob{}, outputs: map[string]string{}}

	remoteRules := make([]toolexec.TrimpathRule, len(c.Trimpath))
	for i, r := range c.Trimpath {
		remoteRules[i] = toolexec.TrimpathRule{
			Prefix:      "${INPUT_ROOT}/" + dirSrc + "/" + strconv.Itoa(i) + trailingSep(r.Prefix),
			Replacement: r.Replacement,
		}
	}

	added := map[string]bool{}
	addFile := func(remote, local string) error {
		if added[remote] {
			return nil
		}
		dg, size, err := executor.DigestFile(local)
		if err != nil {
			return err
		}
		added[remote] = true
		p.blobs[digestKey(dg)] = blob{local: local, size: size}
		p.action.Inputs = append(p.action.Inputs, executor.File{Path: remote, Digest: dg, Size: size})
		return nil
	}

	cmd, err := toolexec.RewriteCompileArgs(args, func(flag, v string) (string, error) {
		switch flag {
		case "":
			remote, ok := underRule(v, c.Trimpath)
			if !ok {
				return "", fmt.Errorf("source %s is outside -trimpath", filepath.Base(v))
			}
			p.sources = append(p.sources, sourceMap{remote: remote, local: v})
			return remote, addFile(remote, v)
		case "-trimpath":
			return toolexec.FormatTrimpath(remoteRules), nil
		case "-o":
			remote := dirOut + "/" + filepath.Base(v)
			p.outputs[remote] = v
			p.action.Outputs = append(p.action.Outputs, remote)
			return remote, nil
		case "-importcfg":
			return "importcfg", p.addImportcfg(v, addFile)
		}
		if valueFlags[flag] {
			return v, nil
		}
		return "", fmt.Errorf("unsupported flag %s", flag)
	})
	if err != nil {
		return nil, err
	}
	if len(p.action.Outputs) == 0 {
		return nil, fmt.Errorf("missing -o")
	}
	p.action.Command = cmd
	sort.Slice(p.sources, func(i, j int) bool { return len(p.sources[i].remote) > len(p.sources[j].remote) })
	return p, nil
}

// addImportcfg reads the importcfg at local, maps each packagefile to
// deps/<n>/<base>, and adds the rewritten importcfg as a generated input.
func (p *dispatchPlan) addImportcfg(local string, addFile func(remote, local string) error) error {
	cfg, err := toolexec.ReadImportcfg(local)
	if err != nil {
		return err
	}
	n := 0
	for i, e := range cfg.Entries {
		if e.Kind != "packagefile" {
			continue
		}
		remote := path.Join(dirDeps, strconv.Itoa(n), filepath.Base(e.Value))
		n++
		if err := addFile(remote, e.Value); err != nil {
			return err
		}
		cfg.Entries[i].Value = remote
	}
	data := cfg.Bytes()
	dg := executor.ComputeDigest(data)
	p.blobs[digestKey(dg)] = blob{data: data, size: int64(len(data))}
	p.action.Inputs = append(p.action.Inputs, executor.File{Path: "importcfg", Digest: dg, Size: int64(len(data))})
	return nil
}

// inputByPath returns the input at remote path rel.
func (p *dispatchPlan) inputByPath(rel string) executor.File {
	for _, in := range p.action.Inputs {
		if in.Path == rel {
			return in
		}
	}
	return executor.File{}
}

// mapOutput replaces the remote source paths compile printed with the local
// arguments go passed, so go rewrites the output as it would a local
// compile's.
func (p *dispatchPlan) mapOutput(b []byte) []byte {
	if len(b) == 0 {
		return b
	}
	pairs := make([]string, 0, 2*len(p.sources))
	for _, s := range p.sources {
		pairs = append(pairs, s.remote, s.local)
	}
	return []byte(strings.NewReplacer(pairs...).Replace(string(b)))
}

// underRule returns the input-root path of local under the first -trimpath
// rule whose prefix contains it, the way compile applies rewrites.
func underRule(local string, rules []toolexec.TrimpathRule) (string, bool) {
	for i, r := range rules {
		rest, ok := cutPathPrefix(local, r.Prefix)
		if !ok {
			continue
		}
		rest = strings.TrimLeft(filepath.ToSlash(rest), "/")
		if rest == "" || strings.HasPrefix(rest, "../") {
			return "", false
		}
		return path.Join(dirSrc, strconv.Itoa(i), rest), true
	}
	return "", false
}

// cutPathPrefix reports whether prefix is a path prefix of s, treating "/"
// and "\" alike and, on Windows, ignoring case, as compile does.
func cutPathPrefix(s, prefix string) (string, bool) {
	if len(prefix) > len(s) {
		return "", false
	}
	for i := 0; i < len(prefix); i++ {
		a, b := s[i], prefix[i]
		if a == '\\' {
			a = '/'
		}
		if b == '\\' {
			b = '/'
		}
		if runtime.GOOS == "windows" {
			a, b = lower(a), lower(b)
		}
		if a != b {
			return "", false
		}
	}
	rest := s[len(prefix):]
	if rest != "" && rest[0] != '/' && rest[0] != '\\' && !strings.HasSuffix(prefix, "/") && !strings.HasSuffix(prefix, `\`) {
		return "", false
	}
	return rest, true
}

func lower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// trailingSep keeps a trailing separator of a local prefix on its remote
// counterpart.
func trailingSep(prefix string) string {
	if strings.HasSuffix(prefix, "/") || strings.HasSuffix(prefix, `\`) {
		return "/"
	}
	return ""
}

func digestKey(d executor.Digest) string { return executor.EncodeDigest(d) }

// open returns the content of a planned blob.
func (b blob) open() (*os.File, []byte, error) {
	if b.local == "" {
		return nil, b.data, nil
	}
	f, err := os.Open(b.local)
	return f, nil, err
}
