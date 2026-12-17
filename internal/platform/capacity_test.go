package platform

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Opt-in. Only local HTTP against a disposable store. Pre-issued test tickets
// keep PoW time out of the saturation measurement.
func TestMixedCapacity(t *testing.T) {
	if os.Getenv("POW_CAPACITY") != "1" {
		t.Skip("set POW_CAPACITY=1")
	}
	a := testApp(t)
	a.Replica = ""
	admin := owner(t, a)
	site := parse[struct {
		Site   site
		Secret string
	}](t, request(a, "POST", "/api/sites", object{"name": "benchmark", "origins": []string{localOrigin}, "actions": []string{"contact"}}, "", admin))
	id := site.Site.ID
	ctx := t.Context()
	must(t, a.db.timedTx(ctx, 5*time.Minute, func(tx *sql.Tx) error {
		_, err := tx.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<1000000)
 INSERT INTO decisions(id,at,site,action,version,features,effect,rule,observations,review)
 SELECT printf('bench%018d',i),unixepoch()-i%2500000,?,'contact',1,'{"group":10,"rollout":50}',CASE WHEN i%2=0 THEN 'allow' ELSE 'deny' END,'baseline','[]',CASE WHEN i%5=0 THEN 'legitimate' ELSE '' END FROM n`, id)
		if err != nil {
			return err
		}
		_, err = tx.Exec(`INSERT INTO flows(id,site,action,origin,operation,version,key_rev,risk,reason,tags,created,expires)
   SELECT id,site,action,?,id,version,1,'normal','baseline','[]',at,at+120 FROM decisions WHERE site=? AND effect='allow'`, localOrigin, id)
		return err
	}))
	startBuild := time.Now()
	if os.Getenv("POW_COLD") != "1" {
		must(t, a.db.refreshReports(ctx, 720))
	}
	t.Logf("build %v", time.Since(startBuild))
	var mu sync.Mutex
	var timings, queue, commit, server, verify, round []float64
	h := a.Handler()
	ms := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		trace := new(txTrace)
		start := time.Now()
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), txTraceKey{}, trace)))
		elapsed := ms(time.Since(start))
		mu.Lock()
		defer mu.Unlock()
		server = append(server, elapsed)
		verify = append(verify, ms(trace.verify))
		queue = append(queue, ms(trace.begin))
		commit = append(commit, ms(trace.commit))
	}))
	defer srv.Close()
	const samples = 160
	p95 := func(v []float64) float64 { slices.Sort(v); return v[(len(v)*95-1)/100] }
	run := func(concurrency int, mixed bool) {
		inputs := make([]string, samples)
		must(t, a.db.tx(ctx, func(tx *sql.Tx) error {
			for i := range inputs {
				op, token := random(18), random(32)
				inputs[i] = asJSON(verifyBody{binding{id, localOrigin, "contact", op}, token})
				if _, err := tx.Exec(`INSERT INTO flows(id,site,action,origin,operation,version,key_rev,risk,reason,tags,created,expires,solved,ticket,deadline)
     VALUES(?,?,'contact',?,?,1,1,'normal','baseline','[]',unixepoch(),unixepoch()+120,unixepoch(),?,unixepoch()+120)`, random(18), id, localOrigin, op, a.ticketDigest(1, token)); err != nil {
					return err
				}
			}
			return nil
		}))
		mu.Lock()
		queue = nil
		commit = nil
		server = nil
		verify = nil
		round = nil
		mu.Unlock()
		reports := make(chan error, 1)
		if mixed {
			go func() {
				repeats := 5
				if os.Getenv("POW_COLD") == "1" {
					repeats = 1
				}
				for range repeats {
					start := time.Now()
					resp := request(a, "GET", "/api/analysis?section=experiments&hours=720&site="+id, nil, "", admin)
					duration := ms(time.Since(start))
					if resp.Code != 200 || !strings.Contains(resp.Body.String(), `"sample":1000000`) {
						reports <- fmt.Errorf("report %d %s", resp.Code, resp.Body.String())
						return
					}
					t.Logf("report %.1f ms", duration)
					timings = append(timings, duration)
				}
				reports <- nil
			}()
		}
		var wg sync.WaitGroup
		for worker := range concurrency {
			wg.Go(func() {
				for i := worker; i < samples; i += concurrency {
					req, err := http.NewRequest("POST", srv.URL+"/v1/siteverify", strings.NewReader(inputs[i]))
					if err != nil {
						t.Error(err)
						return
					}
					req.Host = "127.0.0.1:8787"
					req.Header.Set("Content-Type", "application/json")
					req.Header.Set("Authorization", "Bearer "+site.Secret)
					start := time.Now()
					resp, err := srv.Client().Do(req)
					if err != nil {
						t.Error(err)
						return
					}
					_, err = io.Copy(io.Discard, resp.Body)
					resp.Body.Close()
					if err != nil || resp.StatusCode != 200 {
						t.Errorf("verify %d %v", resp.StatusCode, err)
						return
					}
					elapsed := ms(time.Since(start))
					mu.Lock()
					round = append(round, elapsed)
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		if mixed {
			must(t, <-reports)
		}
		mu.Lock()
		if len(round) != samples || len(server) != samples {
			mu.Unlock()
			t.Fatal("missing requests")
		}
		t.Logf("mixed=%t concurrency=%d n=%d begin=%.2f commit=%.2f verify=%.2f server=%.2f http=%.2f ms P95", mixed, concurrency, samples, p95(queue), p95(commit), p95(verify), p95(server), p95(round))
		mu.Unlock()
		for _, input := range inputs {
			body, e := jsonValue[verifyBody](input)
			must(t, e)
			if request(a, "POST", "/v1/siteverify", body, site.Secret, nil).Code != 400 {
				t.Fatal("replay not rejected")
			}
		}
	}
	for _, n := range []int{1, 8, 16, 32} {
		run(n, false)
	}
	backups := make(chan error, 1)
	go func() { _, err := a.createBackup("manual", "capacity"); backups <- err }()
	for _, n := range []int{1, 8, 16, 32} {
		run(n, true)
	}
	must(t, <-backups)
	t.Logf("report P95 %.2f ms", p95(timings))
}
