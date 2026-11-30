//go:build !linux || android

package app

import "github.com/tangoui/kkdesk/internal/session"

func openHostCursor() (func() (session.CursorShape, bool), func()) {
	return hostCursor, func() {}
}
