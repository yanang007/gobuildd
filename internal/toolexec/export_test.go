package toolexec

// SetParse makes Run parse invocations with f until the returned function
// is called.
func SetParse(f func(args []string, importPath string) Event) (restore func()) {
	old := parse
	parse = f
	return func() { parse = old }
}
