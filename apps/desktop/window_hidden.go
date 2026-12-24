package main

import (
	"context"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

var platformWindowHidden = func(ctx context.Context) bool { return runtime.WindowIsMinimised(ctx) }
