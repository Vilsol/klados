//go:build deadlock

package plugin

import "github.com/sasha-s/go-deadlock"

type (
	mutex   = deadlock.Mutex
	rwMutex = deadlock.RWMutex
)
