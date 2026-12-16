//go:build !windows

package sysproxy

import "errors"

type noopBackend struct{}

func defaultBackend() backend { return noopBackend{} }

func (noopBackend) Supported() bool             { return false }
func (noopBackend) Read() (osProxyState, error) { return osProxyState{}, errors.New("unsupported") }
func (noopBackend) Write(osProxyState) error    { return errors.New("unsupported") }
