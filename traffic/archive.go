package traffic

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

const (
	defaultArchiveBlobLimit     = int64(4 << 30)
	hardArchiveBlobLimit        = int64(32 << 30)
	defaultTrafficSnapshotLimit = int64(256 << 20)
	hardTrafficSnapshotLimit    = int64(4 << 30)
)

var errTrafficArchiveBudget = errors.New("traffic archive exceeds its manifest limit")

type trafficArchiveWriter struct {
	out          io.Writer
	written, max int64
}

func (w *trafficArchiveWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.max-w.written {
		return 0, errTrafficArchiveBudget
	}
	n, err := w.out.Write(p)
	w.written += int64(n)
	return n, err
}

type archiveReadContext struct {
	ctx context.Context
	r   io.Reader
}

func (r archiveReadContext) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

const (
	archiveVersionV1 = 1
	archiveVersionV2 = 2
	// maxIndexCompressedInput leaves room for framing overhead and incompressible data.
	maxIndexCompressedInput = 2 * maxIndexBody
)

// ArchiveSnapshot is the portable traffic subset embedded in one task archive.
// Large content-addressed bodies are copied alongside this manifest rather than
// base64-encoded, preserving deduplication and allowing the tar writer to stream.
type ArchiveSnapshot struct {
	Version   int               `json:"version"`
	Exchanges []ArchiveExchange `json:"exchanges"`
	Blobs     []string          `json:"blobs"`
}

type ArchiveExchange struct {
	ID             string  `json:"id"`
	TS             int64   `json:"ts"`
	Host           string  `json:"host"`
	Method         string  `json:"method"`
	URLTemplate    string  `json:"url_template"`
	URL            string  `json:"url"`
	Status         int     `json:"status"`
	ContentType    string  `json:"content_type"`
	ReqLen         int     `json:"req_len"`
	RespLen        int     `json:"resp_len"`
	ReqHead        string  `json:"req_head"`
	ReqBody        []byte  `json:"req_body,omitempty"`
	ReqBlob        string  `json:"req_blob,omitempty"`
	RespHead       string  `json:"resp_head"`
	RespBody       []byte  `json:"resp_body,omitempty"`
	RespBlob       string  `json:"resp_blob,omitempty"`
	TaskID         string  `json:"task_id,omitempty"`
	Rewritten      bool    `json:"rewritten,omitempty"`
	RewriteRuleIDs []int64 `json:"rewrite_rule_ids,omitempty"`
}

// ExportHosts writes an exact-host snapshot to dir. It holds the traffic writer
// lock while reading SQLite and blobs, so each body and its index row come from
// one consistent point in time.
func (t *Traffic) ExportHosts(hosts []string, dir string) (int64, error) {
	return t.ExportHostsContext(context.Background(), hosts, dir, defaultArchiveBlobLimit)
}

// ExportHostsContext bounds each blob before the archive package is built.
// A changed or symlinked blob fails export rather than copying unintended data.
func (t *Traffic) ExportHostsContext(ctx context.Context, hosts []string, dir string, maxBlobBytes int64) (int64, error) {
	return t.ExportHostsBudget(ctx, hosts, dir, maxBlobBytes, defaultTrafficSnapshotLimit)
}

// ExportHostsBudget streams the version-2 traffic manifest to a private
// temporary file. The final name is published only after all rows and blobs
// have passed their bounds and integrity checks.
func (t *Traffic) ExportHostsBudget(ctx context.Context, hosts []string, dir string, maxBlobBytes, maxSnapshotBytes int64) (int64, error) {
	if t == nil || len(hosts) == 0 {
		return 0, nil
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if maxBlobBytes <= 0 || maxBlobBytes > hardArchiveBlobLimit {
		return 0, errors.New("invalid traffic archive blob limit")
	}
	if maxSnapshotBytes <= 0 || maxSnapshotBytes > hardTrafficSnapshotLimit {
		return 0, errors.New("invalid traffic archive manifest limit")
	}
	if err := os.MkdirAll(filepath.Join(dir, "blobs"), 0o700); err != nil {
		return 0, err
	}
	t.wmu.Lock()
	defer t.wmu.Unlock()
	temporary, err := os.CreateTemp(dir, ".traffic-*.json")
	if err != nil {
		return 0, err
	}
	defer os.Remove(temporary.Name())
	defer temporary.Close()
	manifest := &trafficArchiveWriter{out: temporary, max: maxSnapshotBytes}
	if _, err := manifest.Write([]byte(fmt.Sprintf(`{"version":%d,"exchanges":[`, archiveVersionV2))); err != nil {
		return 0, err
	}
	unique := uniqueArchiveHosts(hosts)
	placeholders := make([]string, len(unique))
	args := make([]any, len(unique))
	for i, host := range unique {
		placeholders[i] = "?"
		args[i] = host
	}
	// Read the ordered IDs first and close that cursor: the bodies then load one
	// exchange at a time, so the export needs a single connection and never keeps
	// more than one exchange's bodies in memory.
	ids, err := t.archiveExchangeIDs(ctx, strings.Join(placeholders, ","), args)
	if err != nil {
		return 0, err
	}
	// The body columns are NULL when their stored size is over the budget, which
	// is checked before any of them is used. No applied rewrite rows give SQL
	// NULL, while applied hooks alone give JSON [].
	exchange, err := t.db.PrepareContext(ctx, `WITH x AS (
  SELECT e.*, b.id IS NOT NULL AS has_body,
    COALESCE(length(CAST(b.req_head AS BLOB)),0)+COALESCE(length(b.req_body),0)+COALESCE(length(CAST(b.resp_head AS BLOB)),0)+COALESCE(length(b.resp_body),0) AS body_bytes
  FROM exchanges e LEFT JOIN exchange_bodies b ON b.id=e.id WHERE e.id=?1)
SELECT x.id,x.ts,x.host,x.method,x.url_template,x.url,x.status,x.content_type,x.req_len,x.resp_len,x.path,COALESCE(x.task_id,''),
  x.has_body, x.body_bytes, COALESCE(b.req_head,''), b.req_body, COALESCE(b.req_blob,''),
  COALESCE(b.resp_head,''), b.resp_body, COALESCE(b.resp_blob,''),
  (SELECT json_group_array(DISTINCT r.rule_id ORDER BY r.rule_id) FILTER (WHERE r.rule_id IS NOT NULL)
   FROM exchange_rewrites r WHERE r.exchange_id=x.id AND r.outcome='applied' HAVING count(*)>0)
FROM x LEFT JOIN exchange_bodies b ON b.id=x.id AND x.body_bytes<=?2`)
	if err != nil {
		return 0, err
	}
	defer exchange.Close()
	blobs := map[string]struct{}{}
	var count int64
	for _, id := range ids {
		var item ArchiveExchange
		var legacyPath string
		var hasBody bool
		var bodyBytes int64
		var ruleIDs sql.NullString
		remaining := maxSnapshotBytes - manifest.written
		if err := exchange.QueryRowContext(ctx, id, remaining).Scan(&item.ID, &item.TS, &item.Host, &item.Method, &item.URLTemplate,
			&item.URL, &item.Status, &item.ContentType, &item.ReqLen, &item.RespLen, &legacyPath, &item.TaskID,
			&hasBody, &bodyBytes, &item.ReqHead, &item.ReqBody, &item.ReqBlob,
			&item.RespHead, &item.RespBody, &item.RespBlob, &ruleIDs); err != nil {
			return 0, err
		}
		if bodyBytes < 0 || bodyBytes > remaining {
			return 0, errTrafficArchiveBudget
		}
		if !hasBody {
			if strings.TrimSpace(legacyPath) == "" {
				return 0, sql.ErrNoRows
			}
			req, readErr := t.readLegacyExchangeFile(legacyPath, "request.http")
			if readErr != nil {
				return 0, readErr
			}
			resp, readErr := t.readLegacyExchangeFile(legacyPath, "response.http")
			if readErr != nil {
				return 0, readErr
			}
			item.ReqHead, item.ReqBody = splitLegacyArchiveHTTP(req)
			item.RespHead, item.RespBody = splitLegacyArchiveHTTP(resp)
			if int64(len(req))+int64(len(resp)) > remaining {
				return 0, errTrafficArchiveBudget
			}
		}
		if ruleIDs.Valid {
			item.Rewritten = true
			if err := json.Unmarshal([]byte(ruleIDs.String), &item.RewriteRuleIDs); err != nil {
				return 0, err
			}
		}
		for _, hash := range []string{item.ReqBlob, item.RespBlob} {
			if hash != "" {
				blobs[hash] = struct{}{}
			}
		}
		encoded, err := json.Marshal(item)
		if err != nil {
			return 0, err
		}
		if count > 0 {
			if _, err := manifest.Write([]byte(",")); err != nil {
				return 0, err
			}
		}
		if _, err := manifest.Write(encoded); err != nil {
			return 0, err
		}
		count++
	}
	if _, err := manifest.Write([]byte(`],"blobs":`)); err != nil {
		return 0, err
	}
	if len(blobs) > 0 {
		hashes := make([]string, 0, len(blobs))
		for hash := range blobs {
			hashes = append(hashes, hash)
		}
		sort.Strings(hashes)
		if _, err := manifest.Write([]byte("[")); err != nil {
			return 0, err
		}
		for i, hash := range hashes {
			if i > 0 {
				if _, err := manifest.Write([]byte(",")); err != nil {
					return 0, err
				}
			}
			encoded, err := json.Marshal(hash)
			if err != nil {
				return 0, err
			}
			if _, err := manifest.Write(encoded); err != nil {
				return 0, err
			}
			if err := t.copyArchiveBlob(ctx, hash, filepath.Join(dir, "blobs"), maxBlobBytes); err != nil {
				return 0, err
			}
		}
		if _, err := manifest.Write([]byte("]")); err != nil {
			return 0, err
		}
	} else if _, err := manifest.Write([]byte("null")); err != nil {
		return 0, err
	}
	if _, err := manifest.Write([]byte("}")); err != nil {
		return 0, err
	}
	if err := errors.Join(temporary.Sync(), ctx.Err()); err != nil {
		return 0, err
	}
	if err := temporary.Close(); err != nil {
		return 0, err
	}
	destination := filepath.Join(dir, "traffic.json")
	if err := os.Remove(destination); err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	if err := os.Rename(temporary.Name(), destination); err != nil {
		return 0, err
	}
	return count, nil
}

// archiveExchangeIDs lists the exchanges of the hosts in manifest order.
func (t *Traffic) archiveExchangeIDs(ctx context.Context, placeholders string, args []any) ([]string, error) {
	rows, err := t.db.QueryContext(ctx, `SELECT id FROM exchanges WHERE host IN (`+placeholders+`) ORDER BY ts,id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (t *Traffic) copyArchiveBlob(ctx context.Context, hash, destinationDir string, maxBytes int64) error {
	if !blobHashRe.MatchString(hash) {
		return errors.New("invalid traffic archive blob hash")
	}
	root, err := os.OpenRoot(t.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	var source *os.File
	var selected os.FileInfo
	for _, relative := range []string{
		filepath.Join("_blobs", "sha256", hash[:2], hash+".bin"),
		filepath.Join("_blobs", "sha256", hash[:2], hash[2:4], hash+".bin"),
	} {
		selected, err = root.Lstat(relative)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !selected.Mode().IsRegular() || selected.Size() < 0 || selected.Size() > maxBytes {
			return errors.New("traffic archive blob is unsafe or exceeds its limit")
		}
		source, err = root.Open(relative)
		if err != nil {
			return err
		}
		opened, statErr := source.Stat()
		if statErr != nil || !opened.Mode().IsRegular() || !os.SameFile(selected, opened) || opened.Size() != selected.Size() {
			source.Close()
			return errors.New("traffic archive blob changed at open")
		}
		break
	}
	if source == nil {
		return errors.New("traffic archive blob is missing")
	}
	defer source.Close()
	temporary, err := os.CreateTemp(destinationDir, ".blob-*")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	hasher := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(temporary, hasher), archiveReadContext{ctx: ctx, r: io.LimitReader(source, maxBytes+1)})
	final, statErr := source.Stat()
	if copyErr == nil {
		copyErr = temporary.Sync()
	}
	closeErr := temporary.Close()
	if err := errors.Join(copyErr, statErr, closeErr, ctx.Err()); err != nil {
		return err
	}
	if n > maxBytes || n != selected.Size() || !os.SameFile(selected, final) || final.Size() != selected.Size() || !final.ModTime().Equal(selected.ModTime()) || hex.EncodeToString(hasher.Sum(nil)) != hash {
		return errors.New("traffic archive blob changed or failed integrity check")
	}
	destination := filepath.Join(destinationDir, hash+".bin")
	if err := os.Remove(destination); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(temporary.Name(), destination)
}

// A blob it writes is added to created, so a failed import removes it again.
func (t *Traffic) copyImportedArchiveBlob(ctx context.Context, root *os.Root, hash string, maxBytes int64, created map[string]struct{}) error {
	relative := filepath.Join("blobs", hash+".bin")
	selected, err := root.Lstat(relative)
	if err != nil {
		return err
	}
	if !selected.Mode().IsRegular() || selected.Size() < 0 || selected.Size() > maxBytes {
		return errors.New("archived traffic blob is unsafe or exceeds its limit")
	}
	source, err := root.Open(relative)
	if err != nil {
		return err
	}
	defer source.Close()
	opened, err := source.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(selected, opened) || opened.Size() != selected.Size() {
		return errors.New("archived traffic blob changed at open")
	}
	storeRoot, err := os.OpenRoot(t.dir)
	if err != nil {
		return err
	}
	defer storeRoot.Close()
	var bucketPath string
	for _, component := range []string{"_blobs", "sha256", hash[:2]} {
		bucketPath = filepath.Join(bucketPath, component)
		info, err := storeRoot.Lstat(bucketPath)
		if errors.Is(err, os.ErrNotExist) {
			if err := storeRoot.Mkdir(bucketPath, 0o700); err != nil {
				return err
			}
			info, err = storeRoot.Lstat(bucketPath)
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errors.New("traffic blob directory is unsafe")
		}
	}
	bucketInfo, err := storeRoot.Lstat(bucketPath)
	if err != nil {
		return err
	}
	bucketRoot, err := storeRoot.OpenRoot(bucketPath)
	if err != nil {
		return err
	}
	defer bucketRoot.Close()
	bucketFile, err := bucketRoot.Open(".")
	if err != nil {
		return err
	}
	openedBucket, statErr := bucketFile.Stat()
	if statErr != nil || !os.SameFile(bucketInfo, openedBucket) {
		bucketFile.Close()
		return errors.New("traffic blob directory changed at open")
	}
	chmodErr := bucketFile.Chmod(0o700)
	closeErr := bucketFile.Close()
	if err := errors.Join(chmodErr, closeErr); err != nil {
		return err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	tempName := ".restore-" + hex.EncodeToString(nonce[:])
	temporary, err := bucketRoot.OpenFile(tempName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer bucketRoot.Remove(tempName)
	hasher := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(temporary, hasher), archiveReadContext{ctx: ctx, r: io.LimitReader(source, maxBytes+1)})
	final, statErr := source.Stat()
	if copyErr == nil {
		copyErr = temporary.Sync()
	}
	closeErr = temporary.Close()
	if err := errors.Join(copyErr, statErr, closeErr, ctx.Err()); err != nil {
		return err
	}
	if n != selected.Size() || n > maxBytes || !os.SameFile(selected, final) || final.Size() != selected.Size() || !final.ModTime().Equal(selected.ModTime()) || hex.EncodeToString(hasher.Sum(nil)) != hash {
		return fmt.Errorf("traffic blob checksum or source identity mismatch: %s", hash)
	}
	destination := hash + ".bin"
	if existing, err := bucketRoot.Lstat(destination); err == nil {
		if !existing.Mode().IsRegular() || existing.Size() != n {
			return errors.New("existing traffic blob is unsafe")
		}
		file, err := bucketRoot.Open(destination)
		if err != nil {
			return err
		}
		openedExisting, statErr := file.Stat()
		if statErr != nil || !openedExisting.Mode().IsRegular() || !os.SameFile(existing, openedExisting) {
			file.Close()
			return errors.New("existing traffic blob changed at open")
		}
		existingHash := sha256.New()
		_, readErr := io.Copy(existingHash, archiveReadContext{ctx: ctx, r: io.LimitReader(file, maxBytes+1)})
		finalExisting, statErr := file.Stat()
		if err := errors.Join(readErr, statErr, ctx.Err()); err != nil {
			file.Close()
			return err
		}
		if !os.SameFile(existing, finalExisting) || hex.EncodeToString(existingHash.Sum(nil)) != hash {
			file.Close()
			return errors.New("existing traffic blob failed integrity check")
		}
		return errors.Join(file.Chmod(0o600), file.Close())
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := bucketRoot.Rename(tempName, destination); err != nil {
		return err
	}
	created[filepath.Join(t.dir, "_blobs", "sha256", hash[:2], destination)] = struct{}{}
	return nil
}

// splitLegacyArchiveHTTP mirrors splitLegacyEvidence's line-based boundary.
func splitLegacyArchiveHTTP(raw []byte) (string, []byte) {
	for start := 0; start < len(raw); {
		relEnd := bytes.IndexByte(raw[start:], '\n')
		if relEnd < 0 {
			break
		}
		end := start + relEnd + 1
		line := raw[start:end]
		if bytes.Equal(line, []byte("\n")) || bytes.Equal(line, []byte("\r\n")) {
			return string(raw[:start]), raw[end:]
		}
		start = end
	}
	return string(raw), nil
}

// ImportArchive imports only missing exchange IDs. Current hot rows always win,
// and repeated restore attempts are safe after a partial external failure.
// Version 1 archives carry no rewrite provenance (imported as unrewritten).
// Version 2 archives carry per-exchange rewritten + rewrite_rule_ids and
// reconstruct minimal applied rows in exchange_rewrites (phase='archived',
// outcome='applied', rule_snapshot=NULL) so RewriteInfo and the rewritten list
// filter return the same provenance without inventing a rule snapshot. An
// archive entry without a recorded task_id stays unowned; the restoring task
// is never inferred from host membership.
func (t *Traffic) ImportArchive(dir string) (int64, error) {
	return t.ImportArchiveContext(context.Background(), dir)
}

// ImportArchiveContext binds the SQLite restore transaction and per-item
// processing to the archive job context. Package size validation remains with
// the caller, before this function opens the extracted manifest.
func (t *Traffic) ImportArchiveContext(ctx context.Context, dir string) (int64, error) {
	return t.ImportArchiveBudget(ctx, dir, defaultTrafficSnapshotLimit, defaultArchiveBlobLimit)
}

// ImportArchiveBudget checks extracted traffic files before loading the
// manifest or copying blobs. Larger historical manifests require an explicit
// reviewed budget override at the archive worker.
func (t *Traffic) ImportArchiveBudget(ctx context.Context, dir string, maxSnapshotBytes, maxBlobBytes int64) (int64, error) {
	if t == nil {
		return 0, nil
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if maxSnapshotBytes <= 0 || maxSnapshotBytes > hardTrafficSnapshotLimit || maxBlobBytes <= 0 || maxBlobBytes > hardArchiveBlobLimit {
		return 0, errors.New("invalid traffic archive restore budget")
	}
	root, err := os.OpenRoot(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer root.Close()
	info, err := root.Lstat("traffic.json")
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > maxSnapshotBytes {
		return 0, errTrafficArchiveBudget
	}
	file, err := root.Open("traffic.json")
	if err != nil {
		return 0, err
	}
	opened, statErr := file.Stat()
	if statErr != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) || opened.Size() != info.Size() {
		file.Close()
		return 0, errors.New("traffic archive manifest changed at open")
	}
	raw, readErr := io.ReadAll(archiveReadContext{ctx: ctx, r: io.LimitReader(file, maxSnapshotBytes+1)})
	final, finalErr := file.Stat()
	closeErr := file.Close()
	if err := errors.Join(readErr, finalErr, closeErr, ctx.Err()); err != nil {
		return 0, err
	}
	if int64(len(raw)) != info.Size() || int64(len(raw)) > maxSnapshotBytes || !os.SameFile(info, final) || final.Size() != info.Size() || !final.ModTime().Equal(info.ModTime()) {
		return 0, errTrafficArchiveBudget
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	var snapshot ArchiveSnapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		return 0, err
	}
	if snapshot.Version != archiveVersionV1 && snapshot.Version != archiveVersionV2 {
		return 0, fmt.Errorf("unsupported traffic archive version %d", snapshot.Version)
	}
	t.wmu.Lock()
	defer t.wmu.Unlock()
	createdBlobs := make(map[string]struct{})
	committed := false
	defer func() {
		if committed {
			return
		}
		for path := range createdBlobs {
			_ = os.Remove(path)
		}
	}()
	for _, hash := range snapshot.Blobs {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if !blobHashRe.MatchString(hash) {
			return 0, fmt.Errorf("invalid archived traffic blob %q", hash)
		}
		if err := t.copyImportedArchiveBlob(ctx, root, hash, maxBlobBytes, createdBlobs); err != nil {
			return 0, err
		}
	}
	tx, err := t.synced.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck
	var imported int64
	for _, item := range snapshot.Exchanges {
		if err := ctx.Err(); err != nil {
			return imported, err
		}
		res, err := tx.Exec(`INSERT OR IGNORE INTO exchanges(id,ts,host,method,url_template,url,status,content_type,req_len,resp_len,path,task_id)
VALUES(?,?,?,?,?,?,?,?,?,?,'',?)`, item.ID, item.TS, item.Host, item.Method, item.URLTemplate,
			item.URL, item.Status, item.ContentType, item.ReqLen, item.RespLen, item.TaskID)
		if err != nil {
			return imported, err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			continue
		}
		reqHeader, respHeader := archiveBodyHeaders(item)
		reqB, err := t.archiveBody(item.ReqBody, item.ReqBlob, reqHeader.Get("Content-Type"), createdBlobs)
		if err != nil {
			return imported, err
		}
		respB, err := t.archiveBody(item.RespBody, item.RespBlob, respHeader.Get("Content-Type"), createdBlobs)
		if err != nil {
			return imported, err
		}
		if _, err := tx.Exec(`INSERT INTO exchange_bodies(id,req_head,req_body,req_blob,resp_head,resp_body,resp_blob)
VALUES(?,?,?,?,?,?,?)`, item.ID, item.ReqHead, reqB.inline, nullIfEmpty(reqB.hash),
			item.RespHead, respB.inline, nullIfEmpty(respB.hash)); err != nil {
			return imported, err
		}
		for _, hash := range []string{reqB.hash, respB.hash} {
			if hash != "" {
				if _, err := tx.Exec(`INSERT OR IGNORE INTO blob_refs(hash,exchange_id) VALUES(?,?)`, hash, item.ID); err != nil {
					return imported, err
				}
			}
		}
		if snapshot.Version >= archiveVersionV2 && item.Rewritten {
			if err := insertArchivedRewriteProvenance(tx, item.ID, item.RewriteRuleIDs); err != nil {
				return imported, err
			}
		}
		if t.fts {
			reqIndex, err := t.archiveIndex(reqB, reqHeader)
			if err != nil {
				return imported, err
			}
			respIndex, err := t.archiveIndex(respB, respHeader)
			if err != nil {
				return imported, err
			}
			var rowID int64
			if err := tx.QueryRow(`SELECT rowid FROM exchanges WHERE id=?`, item.ID).Scan(&rowID); err != nil {
				return imported, err
			}
			content := strings.Join([]string{item.URL, item.ReqHead, reqIndex, item.RespHead, respIndex}, "\n")
			if _, err := tx.Exec(`INSERT INTO ex_fts(rowid,content) VALUES(?,?)`, rowID, content); err != nil {
				return imported, err
			}
		}
		imported++
	}
	if err := ctx.Err(); err != nil {
		return imported, err
	}
	if err := tx.Commit(); err != nil {
		return imported, err
	}
	committed = true
	return imported, nil
}

func archiveBodyHeaders(item ArchiveExchange) (http.Header, http.Header) {
	_, reqHeaders := parseStoredRequestHead(item.ReqHead)
	_, _, respHeaders := parseStoredResponseHead(item.RespHead)
	request := make(http.Header)
	response := make(http.Header)
	request.Set("Content-Type", findHeaderValue(reqHeaders, "Content-Type"))
	response.Set("Content-Type", findHeaderValue(respHeaders, "Content-Type"))
	for _, hdr := range reqHeaders {
		if strings.EqualFold(strings.TrimSpace(hdr.Name), "Content-Encoding") {
			request.Add("Content-Encoding", hdr.Value)
		}
	}
	for _, hdr := range respHeaders {
		if strings.EqualFold(strings.TrimSpace(hdr.Name), "Content-Encoding") {
			response.Add("Content-Encoding", hdr.Value)
		}
	}
	request.Set("Content-Type", externalContentType(parsedHeaderMap(reqHeaders)))
	// content_type is the exact response value selected at capture time. It can
	// intentionally differ from the first rendered header when duplicate header
	// spellings exist, so use it for both spill classification and FTS indexing.
	// Legacy v1 entries can leave it empty and still rely on the stored header.
	if item.ContentType != "" {
		response.Set("Content-Type", item.ContentType)
	}
	return request, response
}

func parsedHeaderMap(headers []HARHeader) map[string]string {
	flat := make(map[string]string, len(headers))
	for _, header := range headers {
		flat[header.Name] = header.Value
	}
	return flat
}

// archiveBody preserves archived previews and hashes. A large legacy inline
// body is spilled only after its exchange row wins INSERT OR IGNORE.
func (t *Traffic) archiveBody(body []byte, hash, contentType string, created map[string]struct{}) (storedBody, error) {
	if hash != "" {
		return storedBody{inline: body, hash: hash}, nil
	}
	if len(body) <= maxInlineBody {
		return t.spill(body, contentType), nil
	}
	sum := sha256.Sum256(body)
	bodyHash := hex.EncodeToString(sum[:])
	path := filepath.Join(t.dir, "_blobs", "sha256", bodyHash[:2], bodyHash+".bin")
	_, statErr := os.Stat(path)
	newBlob := os.IsNotExist(statErr)
	stored := t.spill(body, contentType)
	if stored.hash == "" {
		if newBlob {
			created[path] = struct{}{}
		}
		return storedBody{}, fmt.Errorf("failed to spill archived traffic body %s", bodyHash)
	}
	if newBlob {
		created[path] = struct{}{}
	}
	return stored, nil
}

// archiveIndex mirrors writeViews: spill supplies raw text, while indexBody
// replaces it when Content-Encoding can be decoded. Compressed input and
// decoded output are independently capped.
// Missing or invalid unlisted blobs keep the historical preview-only index
// behavior; errors opening or reading a found blob abort.
func (t *Traffic) archiveIndex(body storedBody, header http.Header) (string, error) {
	raw := body.inline
	if body.hash != "" {
		hash := strings.ToLower(strings.TrimSpace(body.hash))
		if !blobHashRe.MatchString(hash) {
			return string(body.inline), nil
		}
		path, err := t.blobPath(body.hash)
		if err != nil {
			return string(body.inline), nil
		}
		f, err := os.Open(path)
		if err != nil {
			return "", err
		}
		defer f.Close()
		return archiveIndexBlob(f, header)
	}
	text := ""
	if !isBinaryBody(header.Get("Content-Type"), raw) {
		text = string(clipBytes(raw, maxIndexBody))
	}
	if decoded, ok := indexBody(header, raw); ok {
		text = decoded
	}
	return text, nil
}

func archiveIndexBlob(blob io.ReadSeeker, header http.Header) (string, error) {
	if archiveIndexDecodes(header) {
		if decoded, ok := indexBodyReader(header, io.LimitReader(blob, int64(maxIndexCompressedInput))); ok {
			return decoded, nil
		}
		if _, err := blob.Seek(0, io.SeekStart); err != nil {
			return "", err
		}
	}
	raw, err := io.ReadAll(io.LimitReader(blob, int64(maxIndexBody)))
	if err != nil {
		return "", err
	}
	text := ""
	if !isBinaryBody(header.Get("Content-Type"), raw) {
		text = string(raw)
	}
	return text, nil
}

func archiveIndexDecodes(header http.Header) bool {
	if isBinaryBody(header.Get("Content-Type"), nil) {
		return false
	}
	enc, ok := singleContentEncoding(header)
	if !ok {
		return false
	}
	switch enc {
	case "gzip", "x-gzip", "deflate", "br":
		return true
	default:
		return false
	}
}

// insertArchivedRewriteProvenance writes minimal applied rows so RewriteInfo
// and the traffic list's rewritten flag/filter return the exact archived
// provenance without fabricating a rule snapshot or request/response phase.
func insertArchivedRewriteProvenance(tx *sql.Tx, exchangeID string, ruleIDs []int64) error {
	ids := normalizeArchiveRuleIDs(ruleIDs)
	if len(ids) == 0 {
		_, err := tx.Exec(`INSERT INTO exchange_rewrites(exchange_id,seq,phase,rule_id,outcome,reason)
VALUES(?,0,'archived',NULL,'applied','archived')`, exchangeID)
		return err
	}
	for seq, rid := range ids {
		if _, err := tx.Exec(`INSERT INTO exchange_rewrites(exchange_id,seq,phase,rule_id,outcome,reason)
VALUES(?,?,'archived',?,'applied','archived')`, exchangeID, seq, rid); err != nil {
			return err
		}
	}
	return nil
}

func normalizeArchiveRuleIDs(ids []int64) []int64 {
	if len(ids) == 0 {
		return nil
	}
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id > 0 {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return nil
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func uniqueArchiveHosts(hosts []string) []string {
	seen := make(map[string]struct{}, len(hosts))
	out := make([]string, 0, len(hosts))
	for _, host := range hosts {
		host = strings.ToLower(strings.TrimSpace(host))
		if host == "" {
			continue
		}
		if _, exists := seen[host]; exists {
			continue
		}
		seen[host] = struct{}{}
		out = append(out, host)
	}
	sort.Strings(out)
	return out
}
