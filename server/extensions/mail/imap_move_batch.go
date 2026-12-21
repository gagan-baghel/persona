package mail

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

const (
	MaxBatchMove           = 500
	BatchMoveChunkSize     = 50
	batchPreviewFetchChunk = 100
	batchSummaryPreviewMax = 5
	batchChunkTimeout      = NetworkTimeout
	batchMaxTimeout        = 3 * time.Minute
)

func normalizeBatchUIDs(raw []uint32) ([]uint32, error) {
	if len(raw) == 0 || len(raw) > MaxBatchMove {
		return nil, InvalidMove
	}
	seen := make(map[uint32]struct{}, len(raw))
	out := make([]uint32, 0, len(raw))
	for _, uid := range raw {
		if uid == 0 {
			return nil, InvalidMove
		}
		if _, dup := seen[uid]; dup {
			continue
		}
		seen[uid] = struct{}{}
		out = append(out, uid)
	}
	return out, nil
}

func (s *Moves) batchMoveAccount(accountID string, req BatchMoveRequest) (*MailAccount, []uint32, error) {
	uids, err := normalizeBatchUIDs(req.UIDs)
	if err != nil {
		return nil, nil, err
	}
	a, err := s.moveAccountReq(accountID, req.MoveRequest)
	if err != nil {
		return nil, nil, err
	}
	return a, uids, nil
}

func batchPreviewTimeout(count int) time.Duration {
	chunks := (count + batchPreviewFetchChunk - 1) / batchPreviewFetchChunk
	if chunks < 1 {
		chunks = 1
	}
	d := time.Duration(chunks) * NetworkTimeout
	if d > batchMaxTimeout {
		return batchMaxTimeout
	}
	return d
}

func batchMoveTimeout(chunks int) time.Duration {
	if chunks < 1 {
		chunks = 1
	}
	d := time.Duration(chunks+1) * batchChunkTimeout
	if d > batchMaxTimeout {
		return batchMaxTimeout
	}
	return d
}

func checkBatchMailboxes(c *imapclient.Client, caps imap.CapSet, gmail bool, req MoveRequest) (sourceBox, destination string, err error) {
	boxes, err := c.List("", "*", ListOptionsFor(caps, nil)).Collect()
	if err != nil {
		return "", "", FailedAt("list move destinations", err)
	}
	source, ok := selectableMailbox(boxes, req.Mailbox)
	if !ok {
		return "", "", moveMailboxMissing
	}
	destination, err = resolveMoveDestination(boxes, source, req, gmail)
	if err != nil {
		return "", "", err
	}
	return source.Mailbox, destination, nil
}

type batchPreviewItem struct {
	uid     uint32
	from    Address
	subject string
}

type batchPreviewResult struct {
	source       string
	destination  string
	presentUIDs  []uint32
	missingCount int
	items        []batchPreviewItem
}

func previewBatchMove(ctx context.Context, c *imapclient.Client, caps imap.CapSet, gmail bool, uids []uint32, req MoveRequest) (batchPreviewResult, error) {
	sourceBox, destination, err := checkBatchMailboxes(c, caps, gmail, req)
	if err != nil {
		return batchPreviewResult{}, err
	}
	selected, err := c.Select(sourceBox, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return batchPreviewResult{}, FailedAt("select move source", err)
	}
	if selected.UIDValidity != req.UIDValidity {
		return batchPreviewResult{}, moveValidityChanged
	}
	wanted := make(map[uint32]struct{}, len(uids))
	for _, uid := range uids {
		wanted[uid] = struct{}{}
	}
	fetched := make(map[uint32]batchPreviewItem, len(uids))
	for start := 0; start < len(uids); start += batchPreviewFetchChunk {
		if err := ctx.Err(); err != nil {
			return batchPreviewResult{}, err
		}
		end := min(start+batchPreviewFetchChunk, len(uids))
		set := uidSetFrom(uids[start:end])
		msgs, err := c.Fetch(set, &imap.FetchOptions{UID: true, Envelope: true}).Collect()
		if err != nil {
			return batchPreviewResult{}, FailedAt("find move source", err)
		}
		for _, m := range msgs {
			u := uint32(m.UID)
			if _, ok := wanted[u]; !ok {
				continue
			}
			item := batchPreviewItem{uid: u}
			if m.Envelope != nil {
				item.from = FirstAddress(m.Envelope.From)
				item.subject = m.Envelope.Subject
			}
			fetched[u] = item
		}
	}
	out := batchPreviewResult{
		source:      sourceBox,
		destination: destination,
		presentUIDs: make([]uint32, 0, len(fetched)),
		items:       make([]batchPreviewItem, 0, min(len(fetched), batchSummaryPreviewMax)),
	}
	for _, uid := range uids {
		item, ok := fetched[uid]
		if !ok {
			out.missingCount++
			continue
		}
		out.presentUIDs = append(out.presentUIDs, uid)
		if len(out.items) < batchSummaryPreviewMax {
			out.items = append(out.items, item)
		}
	}
	if len(out.presentUIDs) == 0 {
		return batchPreviewResult{}, moveMessageMissing
	}
	return out, nil
}

func uidSetFrom(uids []uint32) imap.UIDSet {
	var set imap.UIDSet
	for _, uid := range uids {
		set.AddNum(imap.UID(uid))
	}
	return set
}

type copyUIDMapping struct {
	validity uint32
	uids     map[uint32]uint32
}

// expandUIDSetBounded expands a static UIDSet into at most limit UIDs. Any wildcard (0),
// inverted range, or range expanding past limit is rejected without unbounded allocation.
func expandUIDSetBounded(set imap.UIDSet, limit int) ([]uint32, bool) {
	if len(set) == 0 || limit <= 0 {
		return nil, false
	}
	out := make([]uint32, 0, limit)
	for _, r := range set {
		if r.Start == 0 || r.Stop == 0 || r.Start > r.Stop {
			return nil, false
		}
		count := uint64(r.Stop) - uint64(r.Start) + 1
		if count > uint64(limit-len(out)) {
			return nil, false
		}
		for u := uint64(r.Start); u <= uint64(r.Stop); u++ {
			out = append(out, uint32(u))
		}
	}
	return out, true
}

// mapCopyUIDs validates an RFC 4315 §4.3 COPYUID response against the chunk's requested UIDs.
// Malformed, mismatched, wildcard, or oversized responses are safely omitted rather than mis-paired.
func mapCopyUIDs(chunk []uint32, validity uint32, source, dest imap.UIDSet) copyUIDMapping {
	if validity == 0 || len(chunk) == 0 {
		return copyUIDMapping{}
	}
	src, ok := expandUIDSetBounded(source, len(chunk))
	if !ok || len(src) != len(chunk) {
		return copyUIDMapping{}
	}
	dst, ok := expandUIDSetBounded(dest, len(chunk))
	if !ok || len(dst) != len(chunk) {
		return copyUIDMapping{}
	}
	wanted := make(map[uint32]struct{}, len(chunk))
	for _, uid := range chunk {
		wanted[uid] = struct{}{}
	}
	seenSrc := make(map[uint32]struct{}, len(chunk))
	seenDst := make(map[uint32]struct{}, len(chunk))
	mapped := make(map[uint32]uint32, len(chunk))
	for i := range src {
		s, d := src[i], dst[i]
		if _, ok := wanted[s]; !ok {
			return copyUIDMapping{}
		}
		if _, dup := seenSrc[s]; dup {
			return copyUIDMapping{}
		}
		if _, dup := seenDst[d]; dup {
			return copyUIDMapping{}
		}
		seenSrc[s] = struct{}{}
		seenDst[d] = struct{}{}
		mapped[s] = d
	}
	return copyUIDMapping{validity: validity, uids: mapped}
}

func (s *Moves) MoveMessages(ctx context.Context, accountID string, req BatchMoveRequest) (BatchMoveResult, error) {
	return s.moveMessagesChecked(ctx, accountID, req, nil)
}

func (s *Moves) moveMessagesChecked(ctx context.Context, accountID string, req BatchMoveRequest, approvedUIDs []uint32) (BatchMoveResult, error) {
	a, uids, err := s.batchMoveAccount(accountID, req)
	if err != nil {
		return BatchMoveResult{}, err
	}
	candidates := uids
	if approvedUIDs != nil {
		if len(approvedUIDs) == 0 {
			return BatchMoveResult{}, moveMessageMissing
		}
		candidates = approvedUIDs
	}

	mu := s.imap.host.Turn(a.ID.String())
	if err := mu.Acquire(ctx); err != nil {
		return BatchMoveResult{}, err
	}
	used := false
	defer func() { s.imap.ReleaseAccount(a.ID.String(), mu, used) }()

	numChunks := (len(candidates) + BatchMoveChunkSize - 1) / BatchMoveChunkSize
	batchCtx, batchCancel := context.WithTimeout(ctx, batchMoveTimeout(numChunks))
	defer batchCancel()

	timeoutErr := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return ErrTimedOut
	}
	runStep := func(stepCtx context.Context, c *imapclient.Client, fn func() error) error {
		done := make(chan error, 1)
		go func() { done <- fn() }()
		select {
		case err := <-done:
			return err
		case <-stepCtx.Done():
			s.imap.Discard(a.ID.String(), c)
			return timeoutErr()
		}
	}

	var (
		c              *imapclient.Client
		caps           imap.CapSet
		sourceBox      string
		dest           string
		presentSet     map[uint32]bool
		reconnectsUsed int
	)
	// Pre-write phase: check capabilities, LIST, SELECT+UIDVALIDITY, and fetch existence.
	// A connection failure before any write command may reconnect at most once (ConnTries).
	for try := 1; ; try++ {
		used = false
		stepCtx, stepCancel := context.WithTimeout(batchCtx, batchPreviewTimeout(len(candidates)))
		connClient, err := s.imap.GetConn(stepCtx, a)
		if stepCtx.Err() != nil {
			stepCancel()
			return BatchMoveResult{}, timeoutErr()
		}
		changed := s.imap.host.RecordLogin(a, err)
		step, why := "connect", ""
		var lost, retryable bool
		if err == nil {
			used = true
			var (
				stepCaps   imap.CapSet
				stepSource string
				stepDest   string
				found      map[uint32]bool
			)
			err = runStep(stepCtx, connClient, func() error {
				var ferr error
				stepCaps, ferr = moveCapabilities(connClient)
				if ferr != nil {
					return ferr
				}
				stepSource, stepDest, ferr = checkBatchMailboxes(connClient, stepCaps, isGmailAccount(a), req.MoveRequest)
				if ferr != nil {
					return ferr
				}
				selected, ferr := connClient.Select(stepSource, &imap.SelectOptions{ReadOnly: false}).Wait()
				if ferr != nil {
					return FailedAt("select move source", ferr)
				}
				if selected.UIDValidity != req.UIDValidity {
					return moveValidityChanged
				}
				found, ferr = fetchPresentUIDs(stepCtx, connClient, candidates)
				if ferr != nil {
					return ferr
				}
				stepCaps, ferr = moveCapabilities(connClient)
				return ferr
			})
			if err == nil {
				stepCancel()
				c, caps, sourceBox, dest, presentSet = connClient, stepCaps, stepSource, stepDest, found
				break
			}
			step = ""
			if !errors.Is(err, ErrTimedOut) && ctx.Err() == nil && ConnEnded(connClient, err) {
				why = s.imap.Discard(a.ID.String(), connClient)
				lost, retryable = true, true
			}
		} else {
			retryable = IsConnError(err)
			lost = retryable && NetworkError(err)
		}
		stepCancel()
		retry := retryable && reconnectsUsed < ConnTries-1 && batchCtx.Err() == nil
		if !errors.Is(err, context.Canceled) && (step != "connect" || changed || !LoginRefused(err)) {
			LogTry(s.imap.host.Logf, a.ID.String(), "batch move", step, try, ConnTries, retry, err, why)
		}
		if retry {
			reconnectsUsed++
			continue
		}
		if lost {
			return BatchMoveResult{}, &UnreachableError{account: a.ID, err: err}
		}
		return BatchMoveResult{}, err
	}

	uidIndex := make(map[uint32]int, len(uids))
	for i, uid := range uids {
		uidIndex[uid] = i
	}
	result := BatchMoveResult{
		Mailbox: dest,
		Total:   len(uids),
		Results: make([]BatchMoveItem, len(uids)),
	}
	presentUIDs := make([]uint32, 0, len(presentSet))
	for i, uid := range uids {
		if presentSet[uid] {
			presentUIDs = append(presentUIDs, uid)
			continue
		}
		result.Results[i] = BatchMoveItem{UID: uid, Status: BatchMoveMissing}
		result.Missing++
	}
	if len(presentUIDs) == 0 {
		return BatchMoveResult{}, moveMessageMissing
	}

	markSkipped := func(skipped []uint32, failure MoveError) {
		var code, msg string
		if failure.code != "" {
			code = failure.Code()
			msg = s.text(failure.Key(), nil)
		}
		for _, uid := range skipped {
			result.Results[uidIndex[uid]] = BatchMoveItem{
				UID:     uid,
				Status:  BatchMoveSkipped,
				Code:    code,
				Message: msg,
			}
			result.Skipped++
		}
	}
	markChunkError := func(chunk []uint32, status BatchMoveStatus, failure MoveError, partialMap copyUIDMapping) {
		code := failure.Code()
		msg := s.text(failure.Key(), nil)
		for _, uid := range chunk {
			item := BatchMoveItem{
				UID:     uid,
				Status:  status,
				Code:    code,
				Message: msg,
			}
			if destUID, ok := partialMap.uids[uid]; ok {
				item.DestUID = destUID
				item.DestUIDValidity = partialMap.validity
			}
			result.Results[uidIndex[uid]] = item
			switch status {
			case BatchMoveFailed:
				result.Failed++
			case BatchMovePartial:
				result.Partial++
			case BatchMoveUnknown:
				result.Unknown++
			}
		}
	}

	reconnectBeforeChunk := func() error {
		if reconnectsUsed >= ConnTries-1 {
			return &UnreachableError{account: a.ID, err: net.ErrClosed}
		}
		reconnectsUsed++
		stepCtx, stepCancel := context.WithTimeout(batchCtx, batchChunkTimeout)
		defer stepCancel()
		newClient, err := s.imap.GetConn(stepCtx, a)
		if stepCtx.Err() != nil {
			return timeoutErr()
		}
		s.imap.host.RecordLogin(a, err)
		if err != nil {
			if IsConnError(err) && NetworkError(err) {
				return &UnreachableError{account: a.ID, err: err}
			}
			return err
		}
		var newCaps imap.CapSet
		pinned := MoveRequest{Mailbox: sourceBox, UIDValidity: req.UIDValidity, ToMailbox: dest}
		err = runStep(stepCtx, newClient, func() error {
			var ferr error
			newCaps, ferr = moveCapabilities(newClient)
			if ferr != nil {
				return ferr
			}
			if _, _, ferr = checkBatchMailboxes(newClient, newCaps, isGmailAccount(a), pinned); ferr != nil {
				return ferr
			}
			selected, ferr := newClient.Select(sourceBox, &imap.SelectOptions{ReadOnly: false}).Wait()
			if ferr != nil {
				return FailedAt("select move source", ferr)
			}
			if selected.UIDValidity != req.UIDValidity {
				return moveValidityChanged
			}
			newCaps, ferr = moveCapabilities(newClient)
			return ferr
		})
		if err != nil {
			if !errors.Is(err, ErrTimedOut) && ctx.Err() == nil && ConnEnded(newClient, err) {
				s.imap.Discard(a.ID.String(), newClient)
				return &UnreachableError{account: a.ID, err: err}
			}
			return err
		}
		c, caps = newClient, newCaps
		return nil
	}

	for chunkIdx, start := 0, 0; start < len(presentUIDs); chunkIdx, start = chunkIdx+1, start+BatchMoveChunkSize {
		end := min(start+BatchMoveChunkSize, len(presentUIDs))
		chunk := presentUIDs[start:end]
		remaining := presentUIDs[start:]
		rest := presentUIDs[end:]

		if s.beforeChunk != nil {
			s.beforeChunk(chunkIdx, c)
		}

		if batchCtx.Err() != nil {
			err := timeoutErr()
			if start == 0 {
				return BatchMoveResult{}, err
			}
			markSkipped(remaining, MoveResponseError(err))
			break
		}

		// Pre-write disconnect check: reconnect at most once and re-verify LIST + SELECT + UIDVALIDITY.
		if Ended(c) {
			s.imap.Discard(a.ID.String(), c)
			if err := reconnectBeforeChunk(); err != nil {
				if start == 0 {
					return BatchMoveResult{}, err
				}
				markSkipped(remaining, MoveResponseError(err))
				break
			}
		}

		chunkCtx, chunkCancel := context.WithTimeout(batchCtx, batchChunkTimeout)
		deadline, _ := chunkCtx.Deadline()
		var (
			chunkPhase  atomic.Uint32
			copyDataPtr atomic.Pointer[imap.CopyData]
		)
		beforeWrite := func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !time.Now().Before(deadline) || chunkPhase.Load() == moveStopped {
				return ErrTimedOut
			}
			return nil
		}
		type chunkOutcome struct {
			mapping copyUIDMapping
			err     error
		}
		done := make(chan chunkOutcome, 1)
		go func() {
			mapping, err := moveChunkOnConn(c, caps, chunk, dest, &chunkPhase, &copyDataPtr, beforeWrite)
			done <- chunkOutcome{mapping: mapping, err: err}
		}()
		var (
			mapping  copyUIDMapping
			chunkErr error
			timed    bool
		)
		select {
		case res := <-done:
			mapping, chunkErr = res.mapping, res.err
		case <-chunkCtx.Done():
			timed = true
			chunkErr = timeoutErr()
		}
		chunkCancel()

		if chunkErr == nil {
			for _, uid := range chunk {
				item := BatchMoveItem{UID: uid, Status: BatchMoveMoved}
				if destUID, ok := mapping.uids[uid]; ok {
					item.DestUID = destUID
					item.DestUIDValidity = mapping.validity
				}
				result.Results[uidIndex[uid]] = item
				result.Moved++
			}
			continue
		}

		// Seal this chunk immediately so a late goroutine step cannot issue STORE/EXPUNGE after timeout/cancel.
		prev := chunkPhase.Swap(moveStopped)
		if timed || ConnEnded(c, chunkErr) {
			s.imap.Discard(a.ID.String(), c)
		}
		if prev == movePreparing {
			if start == 0 {
				return BatchMoveResult{}, chunkErr
			}
			markSkipped(remaining, MoveResponseError(chunkErr))
			break
		}
		status, failure := classifyMoveFailure(prev, chunkErr)
		var partialMap copyUIDMapping
		if cp := copyDataPtr.Load(); status == BatchMovePartial && cp != nil {
			partialMap = mapCopyUIDs(chunk, cp.UIDValidity, cp.SourceUIDs, cp.DestUIDs)
		}
		markChunkError(chunk, status, failure, partialMap)
		markSkipped(rest, MoveError{})
		break
	}
	return result, nil
}

func fetchPresentUIDs(ctx context.Context, c *imapclient.Client, uids []uint32) (map[uint32]bool, error) {
	wanted := make(map[uint32]struct{}, len(uids))
	for _, uid := range uids {
		wanted[uid] = struct{}{}
	}
	found := make(map[uint32]bool, len(uids))
	for start := 0; start < len(uids); start += batchPreviewFetchChunk {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := min(start+batchPreviewFetchChunk, len(uids))
		msgs, err := c.Fetch(uidSetFrom(uids[start:end]), &imap.FetchOptions{UID: true}).Collect()
		if err != nil {
			return nil, FailedAt("find move source", err)
		}
		for _, m := range msgs {
			u := uint32(m.UID)
			if _, ok := wanted[u]; ok {
				found[u] = true
			}
		}
	}
	return found, nil
}

func moveChunkOnConn(
	c *imapclient.Client,
	caps imap.CapSet,
	chunk []uint32,
	dest string,
	phase *atomic.Uint32,
	copyDataPtr *atomic.Pointer[imap.CopyData],
	beforeWrite func() error,
) (copyUIDMapping, error) {
	if err := beforeWrite(); err != nil {
		return copyUIDMapping{}, err
	}
	// Wait for each UIDPLUS step. The library fallback pipelines COPY,
	// STORE and EXPUNGE, which could delete a message after a failed copy.
	uidSet := uidSetFrom(chunk)
	if caps.Has(imap.CapMove) {
		if !phase.CompareAndSwap(movePreparing, moveNative) {
			return copyUIDMapping{}, ErrTimedOut
		}
		data, err := c.Move(uidSet, dest).Wait()
		if err != nil {
			return copyUIDMapping{}, FailedAt("UID MOVE", err)
		}
		src, _ := data.SourceUIDs.(imap.UIDSet)
		dst, _ := data.DestUIDs.(imap.UIDSet)
		return mapCopyUIDs(chunk, data.UIDValidity, src, dst), nil
	}
	if !phase.CompareAndSwap(movePreparing, moveCopying) {
		return copyUIDMapping{}, ErrTimedOut
	}
	data, err := c.Copy(uidSet, dest).Wait()
	if err != nil {
		return copyUIDMapping{}, FailedAt("UID COPY", err)
	}
	copyDataPtr.Store(data)
	if !phase.CompareAndSwap(moveCopying, moveCopied) {
		return copyUIDMapping{}, ErrTimedOut
	}
	if err := beforeWrite(); err != nil {
		return copyUIDMapping{}, err
	}
	if err := c.Store(uidSet, &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}, nil).Close(); err != nil {
		return copyUIDMapping{}, FailedAt("UID STORE", err)
	}
	if err := beforeWrite(); err != nil {
		return copyUIDMapping{}, err
	}
	if err := c.UIDExpunge(uidSet).Close(); err != nil {
		return copyUIDMapping{}, FailedAt("UID EXPUNGE", err)
	}
	return mapCopyUIDs(chunk, data.UIDValidity, data.SourceUIDs, data.DestUIDs), nil
}
