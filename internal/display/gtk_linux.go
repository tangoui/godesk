//go:build linux && !android

package display

import (
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/ebitengine/purego"
)

type gtkAPI struct {
	newBox       func(int32, int32) uintptr
	refSink      func(uintptr) uintptr
	unref        func(uintptr)
	pack         func(uintptr, uintptr, int32, int32, uint32)
	remove       func(uintptr, uintptr)
	show         func(uintptr)
	parent       func(uintptr) uintptr
	get          func(uintptr, string, *uintptr, uintptr)
	timeout      func(uint32, uintptr, uintptr) uint32
	removeSource func(uint32) int32
}

var loadGTK = sync.OnceValues(func() (*gtkAPI, error) {
	var libs []uintptr
	bind := func(name string, fns map[string]any) error {
		handle, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			return err
		}
		libs = append(libs, handle)
		for symbol, fn := range fns {
			ptr, err := purego.Dlsym(handle, symbol)
			if err != nil {
				return err
			}
			purego.RegisterFunc(fn, ptr)
		}
		return nil
	}
	g := new(gtkAPI)
	err := bind("libgtk-3.so.0", map[string]any{"gtk_box_new": &g.newBox, "gtk_box_pack_start": &g.pack,
		"gtk_container_remove": &g.remove, "gtk_widget_show": &g.show, "gtk_widget_get_parent": &g.parent})
	if err == nil {
		err = bind("libgobject-2.0.so.0", map[string]any{"g_object_ref_sink": &g.refSink, "g_object_unref": &g.unref, "g_object_get": &g.get})
	}
	if err == nil {
		err = bind("libglib-2.0.so.0", map[string]any{"g_timeout_add": &g.timeout, "g_source_remove": &g.removeSource})
	}
	if err != nil {
		for i := len(libs) - 1; i >= 0; i-- {
			purego.Dlclose(libs[i])
		}
		return nil, fmt.Errorf("加载 GTK 视频组件失败: %w", err)
	}
	return g, nil
})

var (
	gtkViews    sync.Map // callback ID -> *View
	nextGTKView atomic.Uint64
	gtkViewTick = sync.OnceValue(func() uintptr {
		return purego.NewCallback(func(id uintptr) int32 {
			if v, ok := gtkViews.Load(id); ok {
				return v.(*View).tick()
			}
			return 0
		})
	})
)
