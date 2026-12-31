package nodedelivery

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"

	"coordica/internal/localfile"
)

// PreparedReceipt returns the last actually persisted state, never a remote
// effect whose journal write failed. The reason is a bounded fixed diagnostic.
func PreparedReceipt(dataDir string, g Grant, reason string) (*Receipt, error) {
	path := receiptPath(filepath.Join(dataDir, "node-delivery"), g)
	r, err := load(path, g)
	if err != nil {
		return nil, err
	}
	if r.Evidence == nil {
		return nil, nil
	}
	r.WaitReason = reason
	r.Acknowledged = false
	if err = writeReceipt(path, r); err != nil {
		return nil, err
	}
	return &r, nil
}

// Acknowledge seals only the exact receipt that was sent. The original local
// state remains present for recovery, not removed on an acknowledgement.
func Acknowledge(dataDir string, r Receipt) error {
	path := receiptPath(filepath.Join(dataDir, "node-delivery"), r.Grant)
	current, err := load(path, r.Grant)
	if err != nil {
		return err
	}
	current.Acknowledged = false
	r.Acknowledged = false
	if !reflect.DeepEqual(current, r) {
		return errors.New("node delivery receipt changed before acknowledgement")
	}
	current.Acknowledged = true
	return writeReceipt(path, current)
}

// PendingReceipts is called by an idle Runner before new admission or update.
// An interrupted test is converted to a failed receipt without stop evidence;
// it must not be repeated, and capacity remains unavailable.
func PendingReceipts(dataDir string, recoverTest bool) ([]Receipt, error) {
	dir := filepath.Join(dataDir, "node-delivery")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Receipt
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if err = localfile.CheckPrivate(path); err != nil {
			return nil, err
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		var r Receipt
		err = json.NewDecoder(io.LimitReader(f, 8<<20)).Decode(&r)
		f.Close()
		if err != nil {
			return nil, err
		}
		if recoverTest && r.Stage == "test_pending" {
			r.Stage = "test_failed"
			r.Evidence = &Evidence{Head: r.Grant.Spec.Head, Quiescent: false}
			r.WaitReason = "local_check_failed"
			r.Acknowledged = false
			if err = writeReceipt(path, r); err != nil {
				return nil, err
			}
		}
		if !r.Acknowledged && r.Evidence != nil {
			out = append(out, r)
		}
	}
	return out, nil
}
