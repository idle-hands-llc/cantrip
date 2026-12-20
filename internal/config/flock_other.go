//go:build !linux && !darwin

package config

func lockConfigFile(string) (func(), error) {
	return func() {}, nil
}
