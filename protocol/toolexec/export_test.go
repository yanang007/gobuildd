package toolexec

// CompileParses reports how many compile views have been parsed so far.
func CompileParses() int64 { return compileParses.Load() }
