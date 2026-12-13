package platform

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRollupAndMonthlyArchive(t *testing.T) {
	a := testApp(t)
	s, e := loadSite(a.db.read, demoID)
	must(t, e)
	for range 2 {
		_, e = a.issue(t.Context(), s, demoInput())
		must(t, e)
	}
	_, e = a.db.write.Exec("UPDATE events SET at=at-8*86400")
	must(t, e)
	p := defaultPlan()
	p.EventDays = 7
	p.ArchiveLogs = true
	_, e = a.db.write.Exec("UPDATE meta SET value=? WHERE name='schedule'", asJSON(p))
	must(t, e)
	// An unavailable destination must never cause hot rows to be deleted.
	must(t, os.WriteFile(a.path("logs"), []byte("busy"), 0600))
	if e = a.maintainHistory(t.Context(), stamp()); e == nil {
		t.Fatal("missing error")
	}
	var n int
	count := func(query string, want int) {
		t.Helper()
		must(t, a.db.read.QueryRow(query).Scan(&n))
		if n != want {
			t.Fatalf("%s: %d", query, n)
		}
	}
	count("SELECT count(*) FROM events", 2)
	must(t, os.Remove(a.path("logs")))
	must(t, a.maintainHistory(t.Context(), stamp()))
	count("SELECT count(*) FROM events", 0)
	count("SELECT sum(total) FROM metrics", 2)
	files, e := filepath.Glob(a.path("logs", "*.sqlite"))
	must(t, e)
	if len(files) != 1 {
		t.Fatal(files)
	}
	db, e := sql.Open("sqlite", dbURL(files[0], true))
	must(t, e)
	defer db.Close()
	must(t, db.QueryRow("SELECT count(*) FROM events").Scan(&n))
	if n != 2 {
		t.Fatal(n)
	}
	_, e = a.issue(t.Context(), s, demoInput())
	must(t, e)
	must(t, a.db.aggregate(t.Context()))
	must(t, a.db.aggregate(t.Context()))
	count("SELECT sum(total) FROM metrics", 3)
	count("SELECT max(id) FROM events", 3)
	if a.capacity(maxPlain, 1)["lowSpace"] != true {
		t.Fatal("no disk warning")
	}
}
func TestDashboardRollupTail(t *testing.T) {
	a := testApp(t)
	cookie := owner(t, a)
	s, e := loadSite(a.db.read, demoID)
	must(t, e)
	count := func(expect int) {
		data := parse[struct{ Points []bucketPoint }](t, request(a, "GET", "/api/dashboard?hours=24", nil, "", cookie))
		var sum int
		for _, v := range data.Points {
			sum += v.Issued
		}
		if sum != expect {
			t.Fatal(sum, expect)
		}
	}
	_, e = a.issue(t.Context(), s, demoInput())
	must(t, e)
	count(1)
	must(t, a.db.aggregate(t.Context()))
	count(1)
	_, e = a.issue(t.Context(), s, demoInput())
	must(t, e)
	count(2)
	must(t, a.db.aggregate(t.Context()))
	count(2)
}

func TestLargeBackup(t *testing.T) {
	if os.Getenv("POW_LARGE_BACKUP") != "1" {
		t.Skip("set POW_LARGE_BACKUP=1 with at least 12 GiB free")
	}
	a := testApp(t)
	a.Replica = ""
	must(t, enough(a.Data, 12<<30))
	start := time.Now()
	_, e := a.db.write.Exec("CREATE TABLE payload (n INTEGER PRIMARY KEY, b BLOB)")
	must(t, e)
	for i := 0; i < 129; i++ {
		_, e = a.db.write.Exec("INSERT INTO payload(b) VALUES(zeroblob(16777216))")
		must(t, e)
	}
	info, e := a.createBackup("manual", "large snapshot")
	must(t, e)
	if info.Size <= 2<<30 {
		t.Fatal(info.Size)
	}
	t.Logf("source %d bytes, backup & readback %s", info.Size, time.Since(start))
	path := filepath.Join(t.TempDir(), "decoded.sqlite")
	_, e = unpack(a.backupPath(info.ID), path, a.key("archive"))
	must(t, e)
	db, e := sql.Open("sqlite", dbURL(path, true))
	must(t, e)
	defer db.Close()
	var n int64
	must(t, db.QueryRow("SELECT SUM(length(b)) FROM payload").Scan(&n))
	if n != 129*16777216 {
		t.Fatal(n)
	}
}
