package assets

import "embed"

//go:embed data/*.txt
var Messages embed.FS
