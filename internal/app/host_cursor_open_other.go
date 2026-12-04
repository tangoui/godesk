//go:build !linux || android

package app

import "github.com/tangoui/godesk/internal/session"

func openHostCursor() (func() (session.CursorShape, bool), func()) {
	return hostCursor, func() {}
}
