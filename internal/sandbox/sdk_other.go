//go:build !windows

package sandbox

import "context"

// Unix projects use a pre-existing runtime in the sandbox.
func (*View) PrepareProjectGo(context.Context) error { return nil }
