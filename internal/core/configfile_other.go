//go:build !windows

package core

func dpapiProtect([]byte) ([]byte, error)   { return nil, ErrEncryptedConfigUnsupported }
func dpapiUnprotect([]byte) ([]byte, error) { return nil, ErrEncryptedConfigUnsupported }
