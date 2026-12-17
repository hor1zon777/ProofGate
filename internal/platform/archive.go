package platform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"modernc.org/sqlite"
)

const (
	magic      = "PCBK0001"
	blockSize  = 1 << 20
	maxArchive = 64 << 30
	// 28 bytes of authentication overhead per MiB plus an encrypted header.
	maxPlain = maxArchive - (4 << 20)
)

var badArchive = problem(400, "invalid_backup", "备份损坏、密钥不匹配或版本不兼容")

type archiveInfo struct {
	ID         string `json:"id"`
	Instance   string `json:"instance"`
	Created    int64  `json:"created"`
	Kind       string `json:"kind"`
	Note       string `json:"note"`
	Size       int64  `json:"size"`
	Schema     int    `json:"schema"`
	KeyVersion int    `json:"keyVersion"`
}
type envelope struct {
	Info    archiveInfo `json:"info"`
	DataKey []byte      `json:"key"`
}
type backupFlags struct {
	Pinned   bool   `json:"pinned"`
	Verified int64  `json:"verified"`
	Replica  string `json:"replica"`
	Imported bool   `json:"imported"`
}
type backupEntry struct {
	archiveInfo
	backupFlags
	Broken bool `json:"broken"`
}

func enough(dir string, size int64) error {
	free, err := diskFree(dir)
	if err != nil {
		return err
	}
	if size < 0 || free < uint64(size)+(32<<20) {
		return problem(507, "low_space", "可用空间不足")
	}
	return nil
}
func snapshot(db *database, file string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	defer cancel()
	c, e := db.read.Conn(ctx)
	if e != nil {
		return e
	}
	defer c.Close()
	// Keep the read snapshot stable under concurrent writes. Otherwise an
	// online backup can restart at page one every time the source changes.
	if _, e = c.ExecContext(ctx, "BEGIN"); e != nil {
		return e
	}
	defer c.ExecContext(context.Background(), "ROLLBACK")
	var pinned int
	if e = c.QueryRowContext(ctx, "SELECT count(*) FROM meta").Scan(&pinned); e != nil {
		return e
	}
	return c.Raw(func(driver any) error {
		handle, ok := driver.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("online backup driver unavailable")
		}
		b, err := handle.NewBackup(dbURL(file, false))
		if err != nil {
			return err
		}
		for {
			if ctx.Err() != nil {
				_ = b.Finish()
				return ctx.Err()
			}
			more, err := b.Step(512)
			if err != nil {
				_ = b.Finish()
				return err
			}
			if !more {
				return b.Finish()
			}
			time.Sleep(time.Millisecond)
		}
	})
}
func inspect(path string) (string, error) {
	db, e := sql.Open("sqlite", dbURL(path, true))
	if e != nil {
		return "", e
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if e = checkIntegrity(db); e != nil {
		return "", e
	}
	var instance string
	e = db.QueryRow("SELECT value FROM meta WHERE name='instance'").Scan(&instance)
	return instance, e
}

// The encrypted header holds an independent, random data key for this file.
// Each chunk authenticates its index and the header, including total size.
func (a *App) archiveKey(version int) []byte {
	if version == 1 {
		return a.key("archive")
	}
	return a.key("archive/" + strconv.Itoa(version))
}

func writeArchive(out io.Writer, key func(int) []byte, info archiveInfo, in io.Reader) error {
	header := envelope{Info: info, DataKey: bytesN(32)}
	prefix := []byte(magic)
	if info.KeyVersion > 1 {
		prefix = binary.BigEndian.AppendUint32([]byte("PCBK0002"), uint32(info.KeyVersion))
	}
	box, e := seal(key(info.KeyVersion), []byte(asJSON(header)), prefix)
	if e != nil {
		return e
	}
	if _, e = out.Write(prefix); e != nil {
		return e
	}
	if e = binary.Write(out, binary.BigEndian, uint32(len(box))); e != nil {
		return e
	}
	if _, e = out.Write(box); e != nil {
		return e
	}
	return transferChunks(out, in, header, box, true)
}
func readHeader(in io.Reader, key func(int) []byte) (envelope, []byte, error) {
	var head envelope
	prefix := make([]byte, 8)
	if _, e := io.ReadFull(in, prefix); e != nil {
		return head, nil, badArchive
	}
	version := 1
	switch string(prefix) {
	case magic:
	case "PCBK0002":
		var v uint32
		if binary.Read(in, binary.BigEndian, &v) != nil || v < 2 {
			return head, nil, badArchive
		}
		version = int(v)
		prefix = binary.BigEndian.AppendUint32(prefix, v)
	default:
		return head, nil, badArchive
	}
	var length uint32
	if binary.Read(in, binary.BigEndian, &length) != nil {
		return head, nil, badArchive
	}
	if length < 28 || length > 16384 {
		return head, nil, badArchive
	}
	box := make([]byte, length)
	if _, e := io.ReadFull(in, box); e != nil {
		return head, nil, badArchive
	}
	plain, e := unseal(key(version), box, prefix)
	if e != nil || json.Unmarshal(plain, &head) != nil || len(head.DataKey) != 32 || head.Info.Size < 512 || head.Info.Size > maxPlain || head.Info.Schema != schemaVersion || head.Info.KeyVersion != version || !generationRE.MatchString(head.Info.ID) {
		return head, nil, badArchive
	}
	return head, box, nil
}
func transferChunks(out io.Writer, in io.Reader, header envelope, box []byte, writing bool) error {
	c, e := gcm(header.DataKey)
	if e != nil {
		return e
	}
	hash := sha256.Sum256(box)
	aad := make([]byte, 40)
	copy(aad, hash[:])
	buf := make([]byte, blockSize+c.Overhead())
	encoded := make([]byte, 0, cap(buf))
	var i uint64
	for left := header.Info.Size; left > 0; i++ {
		binary.BigEndian.PutUint64(aad[32:], i)
		size := int(min(left, blockSize))
		left -= int64(size)
		var output []byte
		if writing {
			if _, e = io.ReadFull(in, buf[:size]); e != nil {
				return e
			}
			output = c.Seal(encoded[:0], nil, buf[:size], aad)
		} else {
			block := buf[:size+c.Overhead()]
			if _, e = io.ReadFull(in, block); e != nil {
				return badArchive
			}
			output, e = c.Open(encoded[:0], nil, block, aad)
			if e != nil {
				return badArchive
			}
		}
		if _, e = out.Write(output); e != nil {
			return e
		}
	}
	if n, e := in.Read(buf[:1]); n != 0 || !errors.Is(e, io.EOF) {
		return badArchive
	}
	return nil
}
func streamFile(path string, fn func(*os.File) error) error {
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_EXCL|os.O_CREATE, 0600)
	if e != nil {
		return e
	}
	e = fn(f)
	if e == nil {
		e = f.Sync()
	}
	return errors.Join(e, f.Close())
}
func unpack(path, dest string, key func(int) []byte) (archiveInfo, error) {
	f, e := os.Open(path)
	if e != nil {
		return archiveInfo{}, e
	}
	defer f.Close()
	head, box, e := readHeader(f, key)
	if e != nil {
		return archiveInfo{}, e
	}
	if e = enough(filepath.Dir(dest), head.Info.Size); e != nil {
		return archiveInfo{}, e
	}
	if e = streamFile(dest, func(out *os.File) error { return transferChunks(out, f, head, box, false) }); e != nil {
		return archiveInfo{}, e
	}
	instance, e := inspect(dest)
	if e != nil || instance != head.Info.Instance {
		return archiveInfo{}, badArchive
	}
	return head.Info, nil
}
func (a *App) backupPath(id string) string { return a.path("backups", id+".pcbk") }
func (a *App) flags(id string) backupFlags {
	raw, err := os.ReadFile(a.path("backups", id+".json"))
	var v backupFlags
	if err != nil || json.Unmarshal(raw, &v) != nil {
		v.Pinned = true
		v.Verified = 0
	}
	return v
}
func (a *App) saveFlags(id string, f backupFlags) error {
	return atomicFile(a.path("backups", id+".json"), []byte(asJSON(f)))
}
func (a *App) readEntry(id string) backupEntry {
	entry := backupEntry{archiveInfo: archiveInfo{ID: id}, backupFlags: a.flags(id), Broken: true}
	f, e := os.Open(a.backupPath(id))
	if e != nil {
		return entry
	}
	defer f.Close()
	head, _, e := readHeader(f, a.archiveKey)
	if e != nil || head.Info.ID != id || head.Info.Instance != a.instance {
		return entry
	}
	entry.archiveInfo = head.Info
	entry.Broken = false
	return entry
}
func (a *App) probeArchive(file string) (archiveInfo, error) {
	dir, e := os.MkdirTemp(a.Data, ".trial-")
	if e != nil {
		return archiveInfo{}, e
	}
	defer os.RemoveAll(dir)
	info, e := unpack(file, filepath.Join(dir, "test.sqlite"), a.archiveKey)
	if e != nil {
		return info, e
	}
	if info.Instance != a.instance {
		return info, badArchive
	}
	return info, nil
}
func (a *App) replicate(id string) string {
	if a.Replica == "" {
		return "local"
	}
	if !generationRE.MatchString(id) {
		return "failed"
	}
	dest := filepath.Join(a.Replica, id+".pcbk")
	tmp := dest + "." + random(8) + ".part"
	defer os.Remove(tmp)
	src, e := os.Open(a.backupPath(id))
	if e != nil {
		return "failed"
	}
	defer src.Close()
	hash := sha256.New()
	e = streamFile(tmp, func(out *os.File) error { _, e := io.Copy(io.MultiWriter(out, hash), src); return e })
	if e != nil {
		return "failed"
	}
	f, e := os.Open(tmp)
	if e != nil {
		return "failed"
	}
	copyHash := sha256.New()
	_, e = io.Copy(copyHash, f)
	_ = f.Close()
	if e != nil || !bytes.Equal(hash.Sum(nil), copyHash.Sum(nil)) || os.Rename(tmp, dest) != nil {
		return "failed"
	}
	return "copied"
}
func (a *App) createBackup(kind, note string) (archiveInfo, error) {
	a.progress("检查可用空间")
	var info archiveInfo
	var pages, size int64
	if e := a.db.read.QueryRow("SELECT page_count,page_size FROM pragma_page_count(),pragma_page_size()").Scan(&pages, &size); e != nil {
		return info, e
	}
	if pages*size > maxPlain {
		return info, errors.New("backup exceeds 64 GiB archive capacity")
	}
	if e := enough(a.Data, pages*size*3); e != nil {
		return info, e
	}
	dir, e := os.MkdirTemp(a.Data, ".backup-")
	if e != nil {
		return info, e
	}
	defer os.RemoveAll(dir)
	raw := filepath.Join(dir, "snapshot.sqlite")
	a.progress("在线生成快照")
	if e = snapshot(a.db, raw); e != nil {
		return info, e
	}
	a.progress("检查完整性与外键")
	instance, e := inspect(raw)
	if e != nil {
		return info, fmt.Errorf("snapshot check: %w", e)
	}
	if instance != a.instance {
		return info, badArchive
	}
	stat, e := os.Stat(raw)
	if e != nil {
		return info, e
	}
	if stat.Size() > maxPlain {
		return info, errors.New("snapshot exceeded archive size limit")
	}
	var version int
	e = a.db.tx(context.Background(), func(t *sql.Tx) error {
		var err error
		version, err = nextKey(t, "archive")
		return err
	})
	if e != nil {
		return info, e
	}
	info = archiveInfo{ID: random(16), Instance: instance, Created: stamp(), Kind: kind, Note: note, Size: stat.Size(), Schema: schemaVersion, KeyVersion: version}
	a.progress("分块加密快照")
	tmp := filepath.Join(dir, "package.pcbk")
	f, e := os.Open(raw)
	if e != nil {
		return info, e
	}
	e = streamFile(tmp, func(out *os.File) error { return writeArchive(out, a.archiveKey, info, f) })
	_ = f.Close()
	if e != nil {
		return info, e
	}
	a.progress("解密回读并复检")
	if e = os.Remove(raw); e != nil {
		return info, e
	}
	check, e := a.probeArchive(tmp)
	if e != nil {
		return info, e
	}
	if check != info {
		return info, badArchive
	}
	if e = os.Rename(tmp, a.backupPath(info.ID)); e != nil {
		return info, e
	}
	syncDir(a.path("backups"))
	if a.Replica != "" {
		a.progress("写入并校验异机副本")
	}
	flags := backupFlags{Verified: stamp(), Replica: a.replicate(info.ID), Pinned: kind == "safety"}
	return info, a.saveFlags(info.ID, flags)
}
