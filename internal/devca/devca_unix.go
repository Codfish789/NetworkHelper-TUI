//go:build !windows

package devca

import "errors"

type unixProfileEnvStore struct {
	homeDirFn func() (string, error)
}

func defaultPlatformEnvStore(homeFn func() (string, error)) EnvStore {
	return unixProfileEnvStore{homeDirFn: homeFn}
}

func (u unixProfileEnvStore) homeDir() (string, error) {
	if u.homeDirFn == nil {
		return "", errors.New("home directory resolver is not configured")
	}
	return u.homeDirFn()
}

func (u unixProfileEnvStore) Read(names []string) (map[string]string, error) {
	home, err := u.homeDir()
	if err != nil {
		return nil, err
	}
	return ReadShellProfileFiles(home, names)
}

func (u unixProfileEnvStore) Apply(vars map[string]string) ([]string, error) {
	home, err := u.homeDir()
	if err != nil {
		return nil, err
	}
	return ApplyShellProfileFiles(home, vars)
}

func (u unixProfileEnvStore) Remove(names []string, expectedPath string, samePath func(a, b string) bool) ([]string, []string, []string, error) {
	home, err := u.homeDir()
	if err != nil {
		return nil, nil, nil, err
	}
	return RemoveShellProfileFiles(home, names, expectedPath, samePath)
}
