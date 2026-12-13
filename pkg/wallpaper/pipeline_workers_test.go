package wallpaper

import "testing"

func TestDefaultPipelineWorkers(t *testing.T) {
	tests := []struct {
		name   string
		numCPU int
		want   int
	}{
		{name: "zero fallback", numCPU: 0, want: 1},
		{name: "single logical cpu", numCPU: 1, want: 1},
		{name: "2 logical cpus", numCPU: 2, want: 2},
		{name: "3 logical cpus", numCPU: 3, want: 2},
		{name: "4 logical cpus", numCPU: 4, want: 2},
		{name: "6 logical cpus", numCPU: 6, want: 3},
		{name: "8 logical cpus (M1/M2 or 4C/8T)", numCPU: 8, want: 4},
		{name: "12 logical cpus (6C/12T)", numCPU: 12, want: 6},
		{name: "16 logical cpus (8C/16T)", numCPU: 16, want: 8},
		{name: "24 logical cpus (12C/24T)", numCPU: 24, want: 8},
		{name: "32 logical cpus (16C/32T)", numCPU: 32, want: 8},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := defaultPipelineWorkers(tc.numCPU); got != tc.want {
				t.Fatalf("defaultPipelineWorkers(%d) = %d, want %d", tc.numCPU, got, tc.want)
			}
		})
	}
}

func TestResolvePipelineWorkers_HonorsOverrides(t *testing.T) {
	p := NewMockPreferences()
	cfg := &Config{Preferences: p}

	if got := resolvePipelineWorkers(cfg, 16); got != 8 {
		t.Fatalf("resolvePipelineWorkers(default, 16) = %d, want 8", got)
	}

	cfg.SetMaxConcurrentProcessors(5)
	if got := resolvePipelineWorkers(cfg, 16); got != 5 {
		t.Fatalf("resolvePipelineWorkers(pref=5, 16) = %d, want 5", got)
	}

	cfg.MaxConcurrentProcessors = 1
	if got := resolvePipelineWorkers(cfg, 16); got != 1 {
		t.Fatalf("resolvePipelineWorkers(field=1, 16) = %d, want 1", got)
	}
}
