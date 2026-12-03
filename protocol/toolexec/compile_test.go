package toolexec_test

import (
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// compileCases holds real compile argument lists captured from
// `go build -x` / `go test -x` with -trimpath, for go1.25.12, go1.26.11 and
// go1.27.4. Paths are exactly as go passed them.
var compileCases = map[string]map[string][]string{
	"plain": {
		"go1.25.12": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build395811544\\b001\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\plain=>example.com/plain;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build395811544\\b001=>",
			"-p",
			"main",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"Fo0eLSJd9eD-9buCZ2MP/Fo0eLSJd9eD-9buCZ2MP",
			"-goversion",
			"go1.25.12",
			"-c=4",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build395811544\\b001\\importcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\plain\\main.go",
		},
		"go1.26.11": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3351789640\\b001\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\plain=>example.com/plain;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3351789640\\b001=>",
			"-p",
			"main",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"54MIRmJJ4-i9W--c_B1y/54MIRmJJ4-i9W--c_B1y",
			"-goversion",
			"go1.26.11",
			"-c=24",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3351789640\\b001\\importcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\plain\\main.go",
		},
		"go1.27.4": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build343887301\\b001\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\plain=>example.com/plain;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build343887301\\b001=>",
			"-p",
			"main",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"ptZdnFinkpfNhS7z6NqR/ptZdnFinkpfNhS7z6NqR",
			"-goversion",
			"go1.27.4",
			"-c=24",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build343887301\\b001\\importcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\plain\\main.go",
		},
	},
	"internal": {
		"go1.25.12": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3757911978\\b124\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\testpkg\\p=>example.com/testpkg/p;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3757911978\\b124=>",
			"-p",
			"example.com/testpkg/p",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"xShx_9IKoZk-jGWPkMnk/xShx_9IKoZk-jGWPkMnk",
			"-goversion",
			"go1.25.12",
			"-c=4",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3757911978\\b124\\importcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\testpkg\\p\\p.go",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\testpkg\\p\\p_test.go",
		},
		"go1.26.11": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1218920843\\b127\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\testpkg\\p=>example.com/testpkg/p;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1218920843\\b127=>",
			"-p",
			"example.com/testpkg/p",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"6GLANPUKqv9Idzrqfc4P/6GLANPUKqv9Idzrqfc4P",
			"-goversion",
			"go1.26.11",
			"-c=12",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1218920843\\b127\\importcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\testpkg\\p\\p.go",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\testpkg\\p\\p_test.go",
		},
		"go1.27.4": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build37680953\\b134\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\testpkg\\p=>example.com/testpkg/p;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build37680953\\b134=>",
			"-p",
			"example.com/testpkg/p",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"lLcUbM07fTpkMYe1DkCv/lLcUbM07fTpkMYe1DkCv",
			"-goversion",
			"go1.27.4",
			"-c=14",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build37680953\\b134\\importcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\testpkg\\p\\p.go",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\testpkg\\p\\p_test.go",
		},
	},
	"external": {
		"go1.25.12": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3757911978\\b128\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\testpkg\\q=>example.com/testpkg/q;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3757911978\\b128=>",
			"-p",
			"example.com/testpkg/q_test",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"PtTct9eUC1uATSys6hir/PtTct9eUC1uATSys6hir",
			"-goversion",
			"go1.25.12",
			"-c=4",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3757911978\\b128\\importcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\testpkg\\q\\q_test.go",
		},
		"go1.26.11": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1218920843\\b130\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\testpkg\\q=>example.com/testpkg/q;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1218920843\\b130=>",
			"-p",
			"example.com/testpkg/q_test",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"clKU6tM3zddY8Tm1XKjE/clKU6tM3zddY8Tm1XKjE",
			"-goversion",
			"go1.26.11",
			"-c=20",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1218920843\\b130\\importcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\testpkg\\q\\q_test.go",
		},
		"go1.27.4": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build37680953\\b137\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\testpkg\\q=>example.com/testpkg/q;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build37680953\\b137=>",
			"-p",
			"example.com/testpkg/q_test",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"6iU4aOR8uhRgyV4DljmH/6iU4aOR8uhRgyV4DljmH",
			"-goversion",
			"go1.27.4",
			"-c=14",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build37680953\\b137\\importcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\testpkg\\q\\q_test.go",
		},
	},
	"testmain": {
		"go1.25.12": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3757911978\\b001\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3757911978\\b001\\=>example.com/testpkg/p;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3757911978\\b001=>",
			"-p",
			"main",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"Ux_tYTh_VUlX-daGB-Rd/Ux_tYTh_VUlX-daGB-Rd",
			"-dwarf=false",
			"-goversion",
			"go1.25.12",
			"-c=4",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3757911978\\b001\\importcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3757911978\\b001\\_testmain.go",
		},
		"go1.26.11": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1218920843\\b001\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1218920843\\b001\\=>example.com/testpkg/p;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1218920843\\b001=>",
			"-p",
			"main",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"Co7Xl2pR9IWbK4UJWAin/Co7Xl2pR9IWbK4UJWAin",
			"-dwarf=false",
			"-goversion",
			"go1.26.11",
			"-c=24",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1218920843\\b001\\importcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1218920843\\b001\\_testmain.go",
		},
		"go1.27.4": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build37680953\\b001\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build37680953\\b001\\=>example.com/testpkg/p;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build37680953\\b001=>",
			"-p",
			"main",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"hLQlFkOj4k0w4le3coPo/hLQlFkOj4k0w4le3coPo",
			"-dwarf=false",
			"-goversion",
			"go1.27.4",
			"-c=16",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build37680953\\b001\\importcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build37680953\\b001\\_testmain.go",
		},
	},
	"embed": {
		"go1.25.12": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3377595715\\b001\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\embed=>example.com/embed;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3377595715\\b001=>",
			"-p",
			"main",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"FKCIZMkxx_wQjYkZRinZ/FKCIZMkxx_wQjYkZRinZ",
			"-goversion",
			"go1.25.12",
			"-c=4",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3377595715\\b001\\importcfg",
			"-embedcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3377595715\\b001\\embedcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\embed\\main.go",
		},
		"go1.26.11": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3051243940\\b001\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\embed=>example.com/embed;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3051243940\\b001=>",
			"-p",
			"main",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"jalMEiZ-cJ2L_g3MaEDd/jalMEiZ-cJ2L_g3MaEDd",
			"-goversion",
			"go1.26.11",
			"-c=24",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3051243940\\b001\\importcfg",
			"-embedcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3051243940\\b001\\embedcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\embed\\main.go",
		},
		"go1.27.4": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1067280963\\b001\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\embed=>example.com/embed;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1067280963\\b001=>",
			"-p",
			"main",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"OcFPZTp4DCmkK0zg4-2w/OcFPZTp4DCmkK0zg4-2w",
			"-goversion",
			"go1.27.4",
			"-c=24",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1067280963\\b001\\importcfg",
			"-embedcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1067280963\\b001\\embedcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\embed\\main.go",
		},
	},
	"asm": {
		"go1.25.12": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3289251829\\b001\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\asm=>example.com/asm;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3289251829\\b001=>",
			"-p",
			"main",
			"-lang=go1.23",
			"-buildid",
			"yjDIHmCsn2blXtn0f4ag/yjDIHmCsn2blXtn0f4ag",
			"-goversion",
			"go1.25.12",
			"-symabis",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3289251829\\b001\\symabis",
			"-c=4",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3289251829\\b001\\importcfg",
			"-pack",
			"-asmhdr",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3289251829\\b001\\go_asm.h",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\asm\\main.go",
		},
		"go1.26.11": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1109885139\\b001\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\asm=>example.com/asm;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1109885139\\b001=>",
			"-p",
			"main",
			"-lang=go1.23",
			"-buildid",
			"4sLTaOOjlS0zqJcWfqNR/4sLTaOOjlS0zqJcWfqNR",
			"-goversion",
			"go1.26.11",
			"-symabis",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1109885139\\b001\\symabis",
			"-c=24",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1109885139\\b001\\importcfg",
			"-pack",
			"-asmhdr",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1109885139\\b001\\go_asm.h",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\asm\\main.go",
		},
		"go1.27.4": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3518364081\\b001\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\asm=>example.com/asm;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3518364081\\b001=>",
			"-p",
			"main",
			"-lang=go1.23",
			"-buildid",
			"Y-g65bqbg0YjaF65yDRb/Y-g65bqbg0YjaF65yDRb",
			"-goversion",
			"go1.27.4",
			"-symabis",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3518364081\\b001\\symabis",
			"-c=24",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3518364081\\b001\\importcfg",
			"-pack",
			"-asmhdr",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3518364081\\b001\\go_asm.h",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\asm\\main.go",
		},
	},
	"cover": {
		"go1.25.12": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1513652772\\b141\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\cover=>example.com/cover;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1513652772\\b141=>",
			"-p",
			"example.com/cover",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"hF1BcKuLYf0iiESflL1s/hF1BcKuLYf0iiESflL1s",
			"-goversion",
			"go1.25.12",
			"-coveragecfg=C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1513652772\\b141\\coveragecfg",
			"-c=4",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1513652772\\b141\\importcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1513652772\\b141\\covervars.go",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1513652772\\b141\\cover.cover.go",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\cover\\cover_test.go",
		},
		"go1.26.11": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build4189218732\\b144\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\cover=>example.com/cover;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build4189218732\\b144=>",
			"-p",
			"example.com/cover",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"O_KI2SPTNsWWRbAvRDlN/O_KI2SPTNsWWRbAvRDlN",
			"-goversion",
			"go1.26.11",
			"-coveragecfg=C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build4189218732\\b144\\coveragecfg",
			"-c=24",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build4189218732\\b144\\importcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build4189218732\\b144\\covervars.go",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build4189218732\\b144\\cover.cover.go",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\cover\\cover_test.go",
		},
		"go1.27.4": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build2557082689\\b151\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\cover=>example.com/cover;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build2557082689\\b151=>",
			"-p",
			"example.com/cover",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"hluKDGFlOA5NIcfJRVPB/hluKDGFlOA5NIcfJRVPB",
			"-goversion",
			"go1.27.4",
			"-coveragecfg=C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build2557082689\\b151\\coveragecfg",
			"-c=24",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build2557082689\\b151\\importcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build2557082689\\b151\\covervars.go",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build2557082689\\b151\\cover.cover.go",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\cover\\cover_test.go",
		},
	},
	"pgo": {
		"go1.25.12": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1099868987\\b001\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\pgo=>example.com/pgo;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1099868987\\b001=>",
			"-p",
			"main",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"LV3ekYJAKK7tCSLsY97D/LV3ekYJAKK7tCSLsY97D",
			"-goversion",
			"go1.25.12",
			"-pgoprofile=C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1099868987\\b007\\pgo.preprofile",
			"-c=4",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build1099868987\\b001\\importcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\pgo\\main.go",
		},
		"go1.26.11": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3024274910\\b001\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\pgo=>example.com/pgo;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3024274910\\b001=>",
			"-p",
			"main",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"Xl0Fgp1oczZvx4cMQMLR/Xl0Fgp1oczZvx4cMQMLR",
			"-goversion",
			"go1.26.11",
			"-pgoprofile=C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3024274910\\b007\\pgo.preprofile",
			"-c=24",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3024274910\\b001\\importcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\pgo\\main.go",
		},
		"go1.27.4": {
			"-o",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3252354502\\b001\\_pkg_.a",
			"-trimpath",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\pgo=>example.com/pgo;C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3252354502\\b001=>",
			"-p",
			"main",
			"-lang=go1.23",
			"-complete",
			"-buildid",
			"I4essxXVAUpxLrrEmJds/I4essxXVAUpxLrrEmJds",
			"-goversion",
			"go1.27.4",
			"-pgoprofile=C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3252354502\\b007\\pgo.preprofile",
			"-c=24",
			"-nolocalimports",
			"-importcfg",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\go-build3252354502\\b001\\importcfg",
			"-pack",
			"C:\\Users\\yanan\\AppData\\Local\\Temp\\cap69\\fix\\pgo\\main.go",
		},
	},
}

func TestParseCompile_CapturedShapes(t *testing.T) {
	for shape, byVer := range compileCases {
		for ver, args := range byVer {
			t.Run(shape+"/"+ver, func(t *testing.T) {
				c, err := toolexec.ParseCompile(args)
				if err != nil {
					t.Fatalf("ParseCompile: %v", err)
				}
				if c.Package == "" {
					t.Error("package is empty")
				}
				if len(c.Trimpath) == 0 {
					t.Error("no trimpath rules")
				}
				if len(c.Sources) == 0 {
					t.Error("no sources")
				}
				if c.Output == "" {
					t.Error("no output")
				}
				assertShape(t, shape, args, c)
			})
		}
	}
}

func TestParseCompile_UnknownFlag(t *testing.T) {
	args := append([]string{}, compileCases["plain"]["go1.25.12"]...)
	args = append(args, "-newflagin1.30", "x")
	_, err := toolexec.ParseCompile(args)
	if err == nil {
		t.Fatal("expected an error for an unknown flag")
	}
	if !strings.Contains(err.Error(), "-newflagin1.30") {
		t.Errorf("error should name the flag, got %v", err)
	}
}

func TestParseCompile_ResponseFile(t *testing.T) {
	args := []string{"-p", "main", "-trimpath", "a=>b", "@args.txt"}
	_, err := toolexec.ParseCompile(args)
	if err == nil {
		t.Fatal("expected an error for a response file")
	}
	if !strings.Contains(err.Error(), "@args.txt") {
		t.Errorf("error should name the response file, got %v", err)
	}
}

func TestParseCompile_MissingTrimpathIsNotAnError(t *testing.T) {
	c, err := toolexec.ParseCompile([]string{"-p", "main", "-o", "out.a", "main.go"})
	if err != nil {
		t.Fatalf("ParseCompile: %v; a missing -trimpath is a fact, not an error", err)
	}
	if len(c.Trimpath) != 0 || c.Output != "out.a" || len(c.Sources) != 1 {
		t.Errorf("got %+v, want output out.a, one source and no -trimpath rules", c)
	}
}

// assertShape checks the classification of one captured compile: which
// flags are inputs, which are outputs, and which values landed where.
func assertShape(t *testing.T, shape string, args []string, c toolexec.Compile) {
	t.Helper()
	has := map[string]bool{}
	for _, a := range args {
		name, _, _ := strings.Cut(a, "=")
		if strings.HasPrefix(name, "-") {
			has[name] = true
		}
	}
	check := func(flag, got string) {
		t.Helper()
		if has[flag] && got == "" {
			t.Errorf("%s present but not parsed", flag)
		}
		if !has[flag] && got != "" {
			t.Errorf("%s absent but parsed as %q", flag, got)
		}
	}
	check("-embedcfg", c.Embedcfg)
	check("-symabis", c.Symabis)
	check("-pgoprofile", c.PGOProfile)
	check("-coveragecfg", c.Coveragecfg)
	check("-asmhdr", c.Asmhdr)
	if c.Importcfg == "" {
		t.Error("no importcfg")
	}
	switch shape {
	case "embed":
		if c.Embedcfg == "" {
			t.Error("embed compile has no embedcfg")
		}
	case "asm":
		if c.Symabis == "" || c.Asmhdr == "" {
			t.Error("asm compile missing symabis or asmhdr")
		}
	case "cover":
		if c.Coveragecfg == "" {
			t.Error("cover compile has no coveragecfg")
		}
	case "pgo":
		if c.PGOProfile == "" {
			t.Error("pgo compile has no pgoprofile")
		}
	}
	if len(c.Sources) == 0 {
		t.Error("no sources")
	}
}

func TestRewriteCompileArgsKeepsForm(t *testing.T) {
	args := []string{"-o", "a.a", "-pgoprofile=p.prof", "-pack", "-dwarf=false", "-p", "x", "main.go"}
	got, err := toolexec.RewriteCompileArgs(args, func(flag, v string) (string, error) {
		if flag == "-p" {
			return v, nil
		}
		return "R(" + v + ")", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"-o", "R(a.a)", "-pgoprofile=R(p.prof)", "-pack", "-dwarf=R(false)", "-p", "x", "R(main.go)"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestFormatTrimpathRoundTrip(t *testing.T) {
	v := `C:\src=>example.com/p;C:\work\b001=>`
	c, err := toolexec.ParseCompile([]string{"-trimpath", v, "x.go"})
	if err != nil {
		t.Fatal(err)
	}
	if got := toolexec.FormatTrimpath(c.Trimpath); got != v {
		t.Fatalf("FormatTrimpath = %q, want %q", got, v)
	}
}

func TestCompileFlagKind(t *testing.T) {
	for name, want := range map[string]toolexec.FlagKind{
		"-pack":           toolexec.FlagBool,
		"-p":              toolexec.FlagValue,
		"-memprofilerate": toolexec.FlagValue,
		"-dwarf":          toolexec.FlagOptional,
		"-importcfg":      toolexec.FlagInput,
		"-pgoprofile":     toolexec.FlagInput,
		"-o":              toolexec.FlagOutput,
		"-asmhdr":         toolexec.FlagOutput,
		"-cpuprofile":     toolexec.FlagPath,
		"-I":              toolexec.FlagPath,
	} {
		if got, ok := toolexec.CompileFlagKind(name); !ok || got != want {
			t.Errorf("CompileFlagKind(%q) = %v, %v; want %v, true", name, got, ok, want)
		}
	}
	for _, name := range []string{"-newflag", "", "--", "p"} {
		if _, ok := toolexec.CompileFlagKind(name); ok {
			t.Errorf("CompileFlagKind(%q) reports a known flag", name)
		}
	}
}

func TestMatchTrimpathMatchesLikeCompile(t *testing.T) {
	rules := []toolexec.TrimpathRule{
		{Prefix: `C:\w\b001\`, Replacement: "example.com/p"}, // trailing separator: matches nothing
		{Prefix: `C:\w\b001`, Replacement: ""},
		{Prefix: `/src/P`, Replacement: "example.com/q"},
	}
	for _, c := range []struct {
		p    string
		i    int
		rest string
		ok   bool
	}{
		{`C:\w\b001\_testmain.go`, 1, "_testmain.go", true},
		{`c:/W/B001/x.go`, 1, "x.go", true},  // separators and case fold
		{`/src/p/a\b.go`, 2, "a/b.go", true}, // a backslash is a separator on every OS
		{`/src/pkg/a.go`, 0, "", false},      // not a path prefix
		{`C:\w\b001`, 0, "", false},          // the prefix itself: empty remainder
		{`C:\w\b001\..\x.go`, 0, "", false},  // escapes its rule
		{`/src/p/..`, 0, "", false},          // the rule's parent
		{`/elsewhere/x.go`, 0, "", false},    // under no rule
	} {
		i, rest, ok := toolexec.MatchTrimpath(rules, c.p)
		if i != c.i || rest != c.rest || ok != c.ok {
			t.Errorf("MatchTrimpath(%q) = %d, %q, %v; want %d, %q, %v", c.p, i, rest, ok, c.i, c.rest, c.ok)
		}
	}
}
