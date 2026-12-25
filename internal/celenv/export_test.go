package celenv

// InCore: p compiles against the core environment of e.
func InCore(e *Env, p *Parsed) bool { return p.Env == e.core }
