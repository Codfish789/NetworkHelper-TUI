//go:build !linux && !darwin && !windows

package coremgr

import (
	"context"
	"fmt"
	"os/exec"
)

func configureDetached(_ *exec.Cmd) {}

func platformServiceStatus(_ context.Context) ServiceStatus {
	return ServiceStatus{Platform: "other", Manager: "unsupported", Detail: "unsupported OS"}
}

func platformInstallService(_ context.Context, _ LaunchOptions) error {
	return fmt.Errorf("OS service installation is unsupported on this platform")
}

func platformUninstallService(_ context.Context) error {
	return fmt.Errorf("OS service removal is unsupported on this platform")
}
