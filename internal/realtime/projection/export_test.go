package projection

// SetBudgets replaces the template cell budgets until the returned restore.
func SetBudgets(cell, total int64) (restore func()) {
	c, t := cellBudget.Load(), totalBudget.Load()
	cellBudget.Store(cell)
	totalBudget.Store(total)
	return func() {
		cellBudget.Store(c)
		totalBudget.Store(t)
	}
}
