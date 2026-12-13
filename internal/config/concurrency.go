package config

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	threadsMin   = 2
	threadsMax   = 8
	processesMax = 4
)

// Concurrency コンテナに割り当てられたCPUから決める並列度。
type Concurrency struct {
	JobProcesses, JobThreads, DBPool int
}

func concurrency(lookup Lookup, cgroup string, cores int) (Concurrency, error) {
	if n := cgroupCPUs(cgroup); n > 0 {
		cores = n
	}
	var c Concurrency
	var web int
	threads := min(max(cores, threadsMin), threadsMax)
	for _, s := range []struct {
		dst      *int
		key      string
		fallback func() int
	}{
		{&c.JobProcesses, "JOB_CONCURRENCY", func() int { return max(min((cores+1)/2, processesMax), 1) }},
		{&c.JobThreads, "JOB_THREADS", func() int { return threads }},
		{&web, "RAILS_MAX_THREADS", func() int { return threads }},
		{&c.DBPool, "DB_POOL", func() int { return max(c.JobThreads+2, web+1) }},
	} {
		v, ok := lookup(s.key)
		if !ok {
			*s.dst = s.fallback()
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || n < 1 {
			return Concurrency{}, fmt.Errorf("%sは正の整数で指定してください: %q", s.key, v)
		}
		*s.dst = n
	}
	return c, nil
}

// cgroupCPUs CPUの割り当て上限。制限がなければ0を返す。
func cgroupCPUs(dir string) int {
	read := func(name string) []string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil
		}
		return strings.Fields(string(b))
	}
	f := read("cpu.max")
	if f == nil {
		f = append(read("cpu/cpu.cfs_quota_us"), read("cpu/cpu.cfs_period_us")...)
	}
	if len(f) != 2 {
		return 0
	}
	quota, err1 := strconv.ParseFloat(f[0], 64)
	period, err2 := strconv.ParseFloat(f[1], 64)
	if err1 != nil || err2 != nil || quota <= 0 || period <= 0 {
		return 0
	}
	return max(int(math.Ceil(quota/period)), 1)
}
