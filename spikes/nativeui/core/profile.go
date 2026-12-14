package core

import (
	"log"
	"os"
	"runtime"
	"runtime/pprof"
	"strconv"
	"time"
)

// Profile writes a CPU profile to SPIKE_CPUPROFILE and an allocation
// profile to SPIKE_MEMPROFILE, both covering SPIKE_PROFILE_SECONDS (default
// 30) from the call, for comparing the spikes' own per-frame work.
func Profile() {
	cpu, mem := os.Getenv("SPIKE_CPUPROFILE"), os.Getenv("SPIKE_MEMPROFILE")
	if cpu == "" && mem == "" {
		return
	}
	secs, err := strconv.Atoi(os.Getenv("SPIKE_PROFILE_SECONDS"))
	if err != nil || secs <= 0 {
		secs = 30
	}
	var f *os.File
	if cpu != "" {
		if f, err = os.Create(cpu); err != nil {
			log.Println(err)
			return
		}
		if err := pprof.StartCPUProfile(f); err != nil {
			log.Println(err)
			return
		}
	}
	runtime.MemProfileRate = 64 << 10
	time.AfterFunc(time.Duration(secs)*time.Second, func() {
		if f != nil {
			pprof.StopCPUProfile()
			_ = f.Close()
		}
		if mem != "" {
			if m, err := os.Create(mem); err == nil {
				_ = pprof.Lookup("allocs").WriteTo(m, 0)
				_ = m.Close()
			}
		}
		log.Println("profiles written")
	})
}
