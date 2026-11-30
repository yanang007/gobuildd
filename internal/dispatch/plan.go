package dispatch

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// Layout of the input root (ADR 0010). Every path in a dispatched action is
// relative to it, with "/" separators.
//
//	src/<i>/...       files under the i-th -trimpath prefix
//	deps/<n>/<base>   archives named by importcfg packagefile entries
//	files/<n>/<base>  other inputs outside every -trimpath prefix
//	importcfg         the rewritten importcfg
//	embedcfg          the rewritten embedcfg
//	out/<base>        the files compile writes
const (
	dirSrc   = "src"
	dirDeps  = "deps"
	dirFiles = "files"
	dirOut   = "out"
)

// inputFlags are the compile flags whose value is a file compile reads as
// is, with no paths inside.
var inputFlags = map[string]bool{"-symabis": true, "-pgoprofile": true, "-coveragecfg": true}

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

// Reasons plan reports a compile as not dispatchable, besides those of
// toolexec.ParseCompile.
var (
	errOutsideTrimpath = errors.New("source outside -trimpath")
	errUnsupportedFlag = errors.New("unsupported flag")
)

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
	nfiles := 0
	// remoteOf maps a local input outside the sources to the input root:
	// under its -trimpath rule when it has one, so compile sees the same
	// trimmed path, else under files/.
	remoteOf := func(local string) string {
		if r, ok := underRule(local, c.Trimpath); ok {
			return r
		}
		r := path.Join(dirFiles, strconv.Itoa(nfiles), filepath.Base(local))
		nfiles++
		return r
	}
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
				return "", fmt.Errorf("%w: %s", errOutsideTrimpath, filepath.Base(v))
			}
			p.sources = append(p.sources, sourceMap{remote: remote, local: v})
			return remote, addFile(remote, v)
		case "-trimpath":
			// The local rules stay after the remote ones: //line directives in
			// generated files (cover, cgo) name client paths, which must trim
			// as they would locally.
			return toolexec.FormatTrimpath(append(remoteRules, c.Trimpath...)), nil
		case "-o", "-asmhdr":
			remote := dirOut + "/" + filepath.Base(v)
			if _, dup := p.outputs[remote]; dup {
				return "", fmt.Errorf("two outputs named %s", filepath.Base(v))
			}
			p.outputs[remote] = v
			p.action.Outputs = append(p.action.Outputs, remote)
			return remote, nil
		case "-importcfg":
			return "importcfg", p.addImportcfg(v, addFile)
		case "-embedcfg":
			return "embedcfg", p.addEmbedcfg(v, remoteOf, addFile)
		}
		if inputFlags[flag] {
			remote := remoteOf(v)
			return remote, addFile(remote, v)
		}
		if valueFlags[flag] {
			return v, nil
		}
		return "", fmt.Errorf("%w %s", errUnsupportedFlag, flag)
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

// addEmbedcfg reads the embedcfg at local, maps each embedded file to the
// input root, and adds the rewritten embedcfg as a generated input.
func (p *dispatchPlan) addEmbedcfg(local string, remoteOf func(string) string, addFile func(remote, local string) error) error {
	cfg, err := toolexec.ReadEmbedcfg(local)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(cfg.Files))
	for name := range cfg.Files {
		names = append(names, name)
	}
	sort.Strings(names) // a stable mapping gives a stable embedcfg digest
	for _, name := range names {
		remote := remoteOf(cfg.Files[name])
		if err := addFile(remote, cfg.Files[name]); err != nil {
			return err
		}
		cfg.Files[name] = remote
	}
	data, err := cfg.Bytes()
	if err != nil {
		return err
	}
	dg := executor.ComputeDigest(data)
	p.blobs[digestKey(dg)] = blob{data: data, size: int64(len(data))}
	p.action.Inputs = append(p.action.Inputs, executor.File{Path: "embedcfg", Digest: dg, Size: int64(len(data))})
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
		// compile treats a backslash as a separator on every OS (objabi.hasPathPrefix).
		rest = strings.TrimLeft(strings.ReplaceAll(rest, `\`, "/"), "/")
		if rest == "" || strings.HasPrefix(rest, "../") {
			return "", false
		}
		return path.Join(dirSrc, strconv.Itoa(i), rest), true
	}
	return "", false
}

// cutPathPrefix reports whether prefix is a path prefix of s and returns
// the rest. It mirrors hasPathPrefix in cmd/internal/objabi, which compile
// uses for -trimpath: "/" and "\" are alike, ASCII case is ignored on every
// OS, and s must end or continue with a separator right after prefix, so a
// prefix that itself ends in a separator matches no file.
func cutPathPrefix(s, prefix string) (string, bool) {
	if len(prefix) > len(s) {
		return "", false
	}
	for i := 0; i < len(prefix); i++ {
		if fold(s[i]) != fold(prefix[i]) {
			return "", false
		}
	}
	rest := s[len(prefix):]
	if rest != "" && rest[0] != '/' && rest[0] != '\\' {
		return "", false
	}
	return rest, true
}

func fold(c byte) byte {
	switch {
	case 'A' <= c && c <= 'Z':
		return c + 'a' - 'A'
	case c == '\\':
		return '/'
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
