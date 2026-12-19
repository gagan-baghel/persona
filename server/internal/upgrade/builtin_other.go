//go:build !unix

package upgrade

import "context"

func (s InstallState) WaitBuiltinStopped(context.Context) error { return ErrInstallState }
