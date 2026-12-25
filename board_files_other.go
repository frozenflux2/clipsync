//go:build !linux

package main

import (
	"context"

	"golang.design/x/clipboard"
)

func writeFiles(ctx context.Context, paths []string) error {
	_, err := clipboard.WriteFiles(ctx, paths)
	return err
}

// macOS and Windows count every copy, even of the same thing again.
func watchRecopied(context.Context) <-chan struct{} { return nil }
