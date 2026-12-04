//go:build !windows && (!darwin || !cgo) && (!linux || android)

package app

import "github.com/tangoui/godesk/internal/session"

func hostCursor() (session.CursorShape, bool) { return session.CursorDefault, false }
