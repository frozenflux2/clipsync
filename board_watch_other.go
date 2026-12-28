//go:build !darwin

package main

import (
	"context"

	"golang.design/x/clipboard"
)

func watchBoard(ctx context.Context) <-chan clipboard.Data {
	return clipboard.Watch(ctx, clipboard.FmtText, clipboard.FmtImage, clipboard.FmtFiles)
}
