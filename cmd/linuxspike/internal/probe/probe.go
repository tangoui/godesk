//go:build linux && !android && linuxspike

package probe

import (
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/ebitengine/purego"
)

func Open(soname string) uintptr {
	handle, err := purego.Dlopen(soname, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		log.Fatal(err)
	}
	return handle
}

func Require(ok bool, format string, args ...any) {
	if !ok {
		log.Fatalf(format, args...)
	}
}

func Timing(name string, times []time.Duration) {
	sorted := slices.Clone(times)
	slices.Sort(sorted)
	var sum time.Duration
	for _, elapsed := range sorted {
		sum += elapsed
	}
	fmt.Printf("%s n=%d min=%s median=%s p95=%s max=%s mean=%s\n",
		name, len(sorted), sorted[0], sorted[(len(sorted)-1)/2],
		sorted[(95*len(sorted)+99)/100-1], sorted[len(sorted)-1], sum/time.Duration(len(sorted)))
}
