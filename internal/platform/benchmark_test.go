package platform

import (
	"sort"
	"sync"
	"testing"
	"time"

	altcha "github.com/altcha-org/altcha-lib-go/v2"
)

// Run with -benchtime=150x -cpu=8. Each goroutine is a full client and server
// pair. Client solving is excluded from each reported server percentile.
func BenchmarkVerification(b *testing.B) {
	a, e := Open(Config{Data: b.TempDir(), Origin: localOrigin, Demo: true})
	if e != nil {
		b.Fatal(e)
	}
	defer a.Close()
	s, e := loadSite(a.db.read, demoID)
	if e != nil {
		b.Fatal(e)
	}
	regular := 20
	s.Policy.Cost = &regular
	s.Policy.PerIP = 100000
	s.Policy.PerMinute = 100000
	if _, e = a.db.write.Exec("UPDATE sites SET policy=?", asJSON(s.Policy)); e != nil {
		b.Fatal(e)
	}
	var mu sync.Mutex
	values := map[string][]float64{"issue": {}, "solve_client": {}, "accept": {}, "verify": {}}
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			input := demoInput()
			t0 := time.Now()
			challenge, e := a.issue(b.Context(), s, input)
			if e != nil {
				b.Error(e)
				return
			}
			t1 := time.Now()
			c := challenge.(altcha.Challenge)
			sol, e := altcha.SolveChallenge(altcha.SolveChallengeOptions{Challenge: c, DeriveKey: altcha.DeriveKeyPBKDF2()})
			if e != nil || sol == nil {
				b.Error("no solution", e)
				return
			}
			t2 := time.Now()
			answer, e := a.solve(b.Context(), proofBody{Challenge: c, Solution: *sol, Device: "desktop"})
			if e != nil {
				b.Error(e)
				return
			}
			t3 := time.Now()
			_, e = a.verify(b.Context(), s, verifyBody{input.binding, answer.(object)["token"].(string)}, false)
			if e != nil {
				b.Error(e)
				return
			}
			t4 := time.Now()
			mu.Lock()
			for k, dt := range map[string]time.Duration{"issue": t1.Sub(t0), "solve_client": t2.Sub(t1), "accept": t3.Sub(t2), "verify": t4.Sub(t3)} {
				values[k] = append(values[k], float64(dt)/float64(time.Millisecond))
			}
			mu.Unlock()
		}
	})
	b.StopTimer()
	for stage, samples := range values {
		if len(samples) != b.N {
			b.Fatalf("%s: missing samples", stage)
		}
		sort.Float64s(samples)
		b.ReportMetric(samples[(len(samples)*95-1)/100], stage+"_p95_ms")
	}
}
