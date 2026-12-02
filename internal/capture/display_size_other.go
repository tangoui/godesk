//go:build !darwin || !cgo

package capture

func MainDisplaySize(int) (int, int) { return 0, 0 }
