package weeklyreview

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
)

const (
	indexKey      = "index"
	scheduleKey   = "schedule"
	pushedKey     = "pushed"
	meetingKey    = "meeting"
	keptReviews   = 26
	recordTimeout = 10 * time.Second
)

type weekMarker struct {
	Week reviewID `json:"week"`
}

func (svc *service) load(ctx context.Context, key string) ([]byte, string, error) {
	entry, err := svc.hub.StorageGet(ctx, key)
	if rpcCode(err) == "not_found" {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	raw, err := ext.StorageValue(entry.Data)
	return raw, entry.Revision, err
}

func (svc *service) read(ctx context.Context, key string, target any) (string, error) {
	raw, revision, err := svc.load(ctx, key)
	if err == nil && revision != "" {
		err = json.Unmarshal(raw, target)
	}
	return revision, err
}

func put(key string, value any, revision *string) (wire.StorageOperation, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return wire.StorageOperation{}, err
	}
	data, err := ext.StorageBytes(raw)
	return wire.StorageOperation{Key: key, Kind: "put", Data: data, Revision: revision}, err
}

func (svc *service) commit(ctx context.Context, ops ...wire.StorageOperation) error {
	request, err := svc.hub.StorageRequest(ctx)
	if err != nil {
		return err
	}
	_, err = svc.hub.StorageTransaction(ctx, wire.StorageTransactionParams{RequestID: request.RequestID, Operations: ops})
	return err
}

func (svc *service) save(ctx context.Context, key string, value any, rev string) error {
	op, err := put(key, value, &rev)
	if err != nil {
		return err
	}
	return svc.commit(ctx, op)
}

func (svc *service) settings(ctx context.Context) (reviewSettings, string, error) {
	raw, rev, err := svc.load(ctx, settingKey)
	return settingsOf(raw), rev, err
}

func (svc *service) updateSettings(ctx context.Context, raw []byte) (reviewSettings, error) {
	return svc.writeSettings(ctx, raw, "")
}

func (svc *service) writeSettings(ctx context.Context, raw []byte, condition string) (reviewSettings, error) {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	current, rev, err := svc.settings(ctx)
	if err != nil {
		return current, err
	}
	if condition != "" && condition != strconv.Quote(rev) {
		return current, errSettingsMoved
	}
	next, err := parseSettings(raw, current)
	if err != nil {
		return current, errors.Join(errInvalidSettings, err)
	}
	err = svc.save(ctx, settingKey, storedSettings(next), rev)
	if err == nil {
		svc.signal()
	}
	return next, err
}

func (svc *service) list(ctx context.Context) (reviewList, string, error) {
	var index reviewList
	rev, err := svc.read(ctx, indexKey, &index)
	if index.Reviews == nil {
		index.Reviews = []reviewSummary{}
	}
	return index, rev, err
}

func (svc *service) newest(ctx context.Context, id reviewID) (bool, error) {
	index, _, err := svc.list(ctx)
	return len(index.Reviews) > 0 && index.Reviews[0].ID == id, err
}

type storedReview struct {
	reviewData
	revision string
	blob     string
}

func reviewKey(id reviewID) string { return "review." + id.String() }

func (svc *service) review(ctx context.Context, id reviewID) (storedReview, error) {
	key := reviewKey(id)
	raw, rev, err := svc.load(ctx, key)
	if err != nil || rev == "" {
		return storedReview{}, err
	}
	var ref blobRef
	if err = json.Unmarshal(raw, &ref); err != nil {
		return storedReview{}, err
	}
	if ref.Blob != "" {
		raw, err = svc.readBlob(ctx, key, ref)
		if err != nil {
			return storedReview{}, err
		}
	}
	result := storedReview{revision: rev, blob: ref.Blob}
	if err = json.Unmarshal(raw, &result.reviewData); err != nil {
		return storedReview{}, err
	}
	if result.ID != id {
		return storedReview{}, errors.New("review does not match its key")
	}
	return result, nil
}

func summaryOf(review reviewData) reviewSummary {
	return reviewSummary{ID: review.ID, State: review.State, From: review.From, To: review.To, Version: review.Version, Title: review.Title, UpdatedAt: review.UpdatedAt}
}

func (svc *service) saveReview(ctx context.Context, record storedReview, extra ...wire.StorageOperation) error {
	index, rev, err := svc.list(ctx)
	if err != nil {
		return err
	}
	index.Reviews = slices.DeleteFunc(index.Reviews, func(line reviewSummary) bool { return line.ID == record.ID })
	index.Reviews = append(index.Reviews, summaryOf(record.reviewData))
	slices.SortFunc(index.Reviews, func(left, right reviewSummary) int { return strings.Compare(right.ID.String(), left.ID.String()) })
	var removed blobRef
	var removedKey string
	if len(index.Reviews) > keptReviews {
		removedKey = reviewKey(index.Reviews[keptReviews].ID)
		oldRev, err := svc.read(ctx, removedKey, &removed)
		if err != nil {
			return err
		}
		extra = append(extra, wire.StorageOperation{Kind: "delete", Key: removedKey, Revision: &oldRev})
		index.Reviews = index.Reviews[:keptReviews]
	}
	indexOp, err := put(indexKey, index, &rev)
	if err != nil {
		return err
	}
	key := reviewKey(record.ID)
	raw, err := json.Marshal(record.reviewData)
	if err != nil {
		return err
	}
	var next blobRef
	if len(raw) > ext.StorageBytesMost {
		next, err = svc.writeBlob(ctx, key, raw)
		if err != nil {
			return err
		}
		raw, _ = json.Marshal(next)
	}
	data, err := ext.StorageBytes(raw)
	if err != nil {
		return err
	}
	op := wire.StorageOperation{Kind: "put", Key: key, Revision: &record.revision, Data: data}
	err = svc.commit(ctx, append(extra, op, indexOp)...)
	if err == nil {
		svc.discardBlob(ctx, key, record.blob)
		svc.discardBlob(ctx, removedKey, removed.Blob)
	} else if rpcCode(err) == "storage_conflict" || rpcCode(err) == "storage_quota" {
		svc.discardBlob(ctx, key, next.Blob)
	}
	return err
}

func (svc *service) keepDigest(ctx context.Context, day time.Time, entry digest) error {
	op, err := put(digestKey+entry.Date, entry, nil)
	if err != nil {
		return err
	}
	keys, err := svc.hub.StorageList(ctx, wire.StorageListParams{Prefix: digestKey, Limit: 32})
	if err != nil {
		return err
	}
	before := digestKey + day.AddDate(0, 0, -digestKeptDays).Format(time.DateOnly)
	ops := []wire.StorageOperation{op}
	for _, item := range keys.Items {
		if item.Key <= before && len(ops) < 32 {
			ops = append(ops, wire.StorageOperation{Kind: "delete", Key: item.Key, Revision: ext.StorageRevision(item.Revision)})
		}
	}
	return svc.commit(ctx, ops...)
}

type blobRef struct {
	Blob  string `json:"blob"`
	Bytes int    `json:"bytes"`
}

func (svc *service) writeBlob(ctx context.Context, key string, raw []byte) (blobRef, error) {
	request, err := svc.hub.StorageRequest(ctx)
	if err != nil {
		return blobRef{}, err
	}
	created, err := svc.hub.StorageBlobCreate(ctx, wire.StorageBlobCreateParams{Key: key, RequestID: request.RequestID})
	if err != nil {
		return blobRef{}, err
	}
	sealed := false
	defer func() {
		if !sealed {
			svc.discardBlob(ctx, key, created.Handle)
		}
	}()
	for offset := 0; offset < len(raw); offset += ext.StorageBytesMost {
		end := min(offset+ext.StorageBytesMost, len(raw))
		data, _ := ext.StorageBytes(raw[offset:end])
		request, err = svc.hub.StorageRequest(ctx)
		if err != nil {
			return blobRef{}, err
		}
		_, err = svc.hub.StorageBlobWrite(ctx, wire.StorageBlobWriteParams{Key: key, Handle: created.Handle, RequestID: request.RequestID, Offset: offset, Data: data})
		if err != nil {
			return blobRef{}, err
		}
	}
	request, err = svc.hub.StorageRequest(ctx)
	if err != nil {
		return blobRef{}, err
	}
	result, err := svc.hub.StorageBlobFinish(ctx, wire.StorageBlobMutateParams{Key: key, Handle: created.Handle, RequestID: request.RequestID})
	if err != nil {
		return blobRef{}, err
	}
	if !result.Complete || result.Bytes != len(raw) {
		return blobRef{}, errors.New("incomplete review blob")
	}
	sealed = true
	return blobRef{Blob: created.Handle, Bytes: result.Bytes}, nil
}

func (svc *service) readBlob(ctx context.Context, key string, ref blobRef) ([]byte, error) {
	var raw []byte
	for {
		part, err := svc.hub.StorageBlobRead(ctx, wire.StorageBlobReadParams{Key: key, Handle: ref.Blob, Offset: len(raw), Limit: ext.StorageBytesMost})
		if err != nil {
			return nil, err
		}
		chunk, err := ext.StorageValue(part.Data)
		if err != nil {
			return nil, err
		}
		if len(chunk) == 0 || part.Offset != len(raw) || part.Bytes != ref.Bytes {
			return nil, errors.New("invalid review blob chunk")
		}
		raw = append(raw, chunk...)
		if part.Eof {
			if len(raw) != ref.Bytes {
				return nil, errors.New("incomplete review blob")
			}
			return raw, nil
		}
	}
}

func (svc *service) discardBlob(ctx context.Context, key, handle string) {
	if handle == "" {
		return
	}
	request, err := svc.hub.StorageRequest(ctx)
	if err == nil {
		_, err = svc.hub.StorageBlobDelete(ctx, wire.StorageBlobMutateParams{Key: key, Handle: handle, RequestID: request.RequestID})
	}
	if err != nil {
		log.Printf("remove obsolete review blob: %v", err)
	}
}
