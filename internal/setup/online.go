package setup

import (
	"path/filepath"
	"sap-gui-stable/internal/update"
	"strings"
)

func ForClient(name string) (Environment, error) {
	if !update.ValidClient(name) {
		return Environment{}, invalid
	}
	if name == DesktopClient {
		return Desktop()
	}
	return User()
}
func versionOf(p string) string {
	dir := filepath.Base(filepath.Dir(p))
	i := strings.LastIndexByte(dir, '-')
	if i <= 0 {
		return ""
	}
	return dir[:i]
}
func (env Environment) Installed(name string) (version, arch string, err error) {
	state, err := env.Preflight(name)
	if err == nil && state.Repairable {
		err = ErrRegistrationMissing
	}
	return state.Version, state.Arch, err
}
func (env Environment) Online(name, arch string, binary []byte, initial bool) (repaired bool, err error) {
	job := &upgrade{binary: binary, probe: verifyService, online: !initial, initial: initial, arch: arch}
	_, e := env.run("install", []string{name}, "", nil, job)
	return job.repaired && e == nil, e
}

func (env Environment) RollbackOnline(name string) error {
	return update.Rollback(name, func() (string, error) {
		if _, err := env.Apply("rollback", []string{name}, ""); err != nil {
			return "", err
		}
		v, _, err := env.Installed(name)
		return v, err
	})
}
