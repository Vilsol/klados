package enrichers

// workloadStatus is the state of a kind that keeps pods running. updating: some of
// them are of an older version, and are about to be replaced.
func workloadStatus(ready, desired int64, updating bool) string {
	switch {
	case desired == 0:
		return "ScaledDown"
	case ready < desired:
		return "NotReady"
	case updating:
		return "Updating"
	}
	return "Ready"
}
