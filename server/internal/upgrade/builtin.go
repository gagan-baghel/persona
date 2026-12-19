package upgrade

// AdmitBuiltin runs before a local built-in Manager can touch configuration or PostgreSQL. Once the candidate
// has committed all affected databases, its matching Manager can start while the Hub confirms its connections.
func (s InstallState) AdmitBuiltin(build int64) error {
	status, err := s.Inspect()
	if err != nil {
		return err
	}
	if status.Phase() == NoAttempt() || (status.Phase() == Committed() && status.Intent().IsCutoverBuild(build)) {
		return nil
	}
	return ErrInstallState
}

// DrainBuiltin lets the service's binary watcher drain the previous process when the installed program is replaced
// for a controlled update. Ordinary replacements use the existing confirmation and idle checks.
func (s InstallState) DrainBuiltin() bool {
	status, err := s.Inspect()
	return err == nil && !status.Intent().Cutover().Empty() && (status.Phase() == Prepared() || status.Phase() == Quiesced())
}
