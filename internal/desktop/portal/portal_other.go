//go:build !linux

package portal

import "context"

func openFile(context.Context, string, Filter) (string, error) { return "", ErrUnavailable }

func saveFile(context.Context, string, string) (string, error) { return "", ErrUnavailable }
