package yamlrule

// HasProcess reports whether the session has a running rule process.
func HasProcess(s *Session) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.proc != nil
}

// KillProcess kills the rule process of the session, the same as a crash of DuckDB.
func KillProcess(s *Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.proc.cmd.Process.Kill()
	<-s.proc.exited
}
