//go:build linux && !android

package desktop

import (
	"context"

	"github.com/tangoui/godesk/internal/core/codec"
	"github.com/tangoui/tango"
	"github.com/tangoui/tango/sys/dialog"
)

func ConfigureCodecConsent(a *tango.App) {
	// One native prompt at a time, including while an abandoned session's
	// dialog is still being dismissed.
	prompt := make(chan struct{}, 1)
	codec.SetOpenH264Consent(func(ctx context.Context) bool {
		select {
		case prompt <- struct{}{}:
		case <-ctx.Done():
			return false
		}
		result := make(chan bool, 1)
		go func() {
			defer func() { <-prompt }()
			if ctx.Err() != nil {
				return
			}
			n, err := dialog.Message(a, dialog.MessageOptions{
				Kind:    dialog.Question,
				Title:   "下载思科 OpenH264",
				Message: "需要下载思科提供的 H.264 编解码器（约 1 MB）才能显示或共享屏幕。下载后保存在本机，供以后使用。是否下载？",
				Buttons: []string{"取消", "下载"},
			})
			result <- err == nil && n == 1
		}()
		select {
		case ok := <-result:
			return ok
		case <-ctx.Done():
			return false
		}
	})
}
