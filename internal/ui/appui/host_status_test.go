package appui

import (
	"testing"

	"github.com/tangoui/godesk/internal/ui/app"
)

func TestHostStatusWhileCodecsPrepare(t *testing.T) {
	hs := app.HostState{Phase: app.HostListening, CodecPreparing: true}
	if got := hostStatus(hs); got != "正在准备视频编解码器，首次启动可能需要几分钟…" {
		t.Fatalf("hostStatus = %q", got)
	}
	hs.CodecPreparing = false
	if got := hostStatus(hs); got != "等待连接…" {
		t.Fatalf("hostStatus after preparing = %q", got)
	}
	hs.Notice, hs.CodecPreparing = "端口被占用", true
	if got := hostStatus(hs); got != "端口被占用" {
		t.Fatalf("a notice should win over preparing, got %q", got)
	}
}
