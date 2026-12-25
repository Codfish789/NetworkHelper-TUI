//go:build !linux && !darwin && !windows

package coremgr

import (
	"context"
	"fmt"
	"os/exec"
)

func configureDetached(_ *exec.Cmd) {}

func configureManaged(_ *exec.Cmd) {}

func bindManagedParentDeath(_ int) (func(), error) {
	return nil, nil
}

func platformServiceStatus(_ context.Context) ServiceStatus {
	return ServiceStatus{Platform: "other", Manager: "unsupported", Detail: "unsupported OS"}
}

func platformInstallService(_ context.Context, _ LaunchOptions) error {
	return fmt.Errorf("OS service installation is unsupported on this platform")
}

func platformUninstallService(_ context.Context) error {
	return fmt.Errorf("OS service removal is unsupported on this platform")
}

func platformStartService(_ context.Context) error {
	return fmt.Errorf("OS service control is unsupported on this platform")
}

func platformStopService(_ context.Context) error {
	return fmt.Errorf("OS service control is unsupported on this platform")
}

func platformWebUIServiceStatus(_ context.Context) ServiceStatus {
	return ServiceStatus{Platform: "other", Manager: "unsupported", Detail: "unsupported OS"}
}

func platformInstallWebUIService(_ context.Context, _ WebUIServiceOptions) error {
	return fmt.Errorf("OS service installation is unsupported on this platform")
}

func platformUninstallWebUIService(_ context.Context) error {
	return fmt.Errorf("OS service removal is unsupported on this platform")
}

func platformRestartWebUIService(_ context.Context) error {
	return fmt.Errorf("OS service restart is unsupported on this platform")
}
