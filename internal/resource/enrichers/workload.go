package enrichers

// workloadStatus is the state of a kind that keeps pods running.
func workloadStatus(ready, desired int64) string {
	switch {
	case desired == 0:
		return "ScaledDown"
	case ready >= desired:
		return "Ready"
	}
	return "NotReady"
}
