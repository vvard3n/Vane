//go:build !darwin && !windows && !linux

package sysproxy

import "errors"

type noopBackend struct{}

func newPlatformBackend() Backend {
	return noopBackend{}
}

func (noopBackend) Apply(Target) (Snapshot, error) {
	return Snapshot{}, errors.New("automatic system proxy is not supported on this OS")
}

func (noopBackend) Update([]string, Target) error {
	return errors.New("automatic system proxy is not supported on this OS")
}

func (noopBackend) Restore(Snapshot) error {
	return nil
}
