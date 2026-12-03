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

// Reasons plan reports a compile as not dispatchable, besides those of
// toolexec.ParseCompile.
var (
	errNotCompile      = errors.New("not a compile")
	errNoTrimpath      = errors.New("missing -trimpath")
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

// plan maps a compile invocation onto the input root, using the compile
// view cached on ev. It fails with a reason the caller records as the
// fallback reason when the compile cannot be dispatched.
func plan(ev *toolexec.Event) (*dispatchPlan, error) {
	c, err := ev.Compile()
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, errNotCompile
	}
	// Without -trimpath the output embeds absolute paths (ADR 0010).
	if len(c.Trimpath) == 0 {
		return nil, errNoTrimpath
	}
	args := ev.Args
	p := &dispatchPlan{blobs: map[string]blob{}, outputs: map[string]string{}}

	remoteRules := make([]toolexec.TrimpathRule, len(c.Trimpath))
	for i, r := range c.Trimpath {
		remoteRules[i] = toolexec.TrimpathRule{
			Prefix:      executor.InputRootPlaceholder + "/" + dirSrc + "/" + strconv.Itoa(i) + trailingSep(r.Prefix),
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
		if kind, known := toolexec.CompileFlagKind(flag); known {
			switch kind {
			case toolexec.FlagInput:
				// a file compile reads as is, with no paths inside
				remote := remoteOf(v)
				return remote, addFile(remote, v)
			case toolexec.FlagValue, toolexec.FlagOptional:
				// no path inside: passes through unchanged
				return v, nil
			}
		}
		// Anything else (a FlagPath flag, whose files the input root does not
		// map, or a bool flag given a value) falls back, so a path the
		// client cannot map never reaches the executor.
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
	i, rest, ok := toolexec.MatchTrimpath(rules, local)
	if !ok {
		return "", false
	}
	return path.Join(dirSrc, strconv.Itoa(i), rest), true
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
