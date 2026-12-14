package station

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strconv"

	"wechat-bot/internal/websession"

	wechatapp "wechat-bot/connected-apps/wechat/adapter"
	"wechat-bot/internal/apphost"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/identity"
)

func (s *stationWechat) deliveryHistory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id := r.PathValue("connection")
	if !artifactID(id, "wechat-") {
		websession.Fail(w, 404, "未找到该连接")
		return
	}
	q := r.URL.Query()
	batch, after := q.Get("batch"), q.Get("after")
	limit := 30
	var err error
	if raw := q.Get("limit"); raw != "" {
		limit, err = strconv.Atoi(raw)
	}
	if err != nil || limit < 1 || batch != "" && !legacyMemoryDigestValid(batch) || after != "" && (batch == "" || !identity.ValidPathID(after)) {
		websession.Fail(w, 400, "请重新选择交接批次和分页位置")
		return
	}
	worker, err := s.worker(id, false)
	if err != nil || worker == nil {
		websession.Fail(w, 404, "未找到该连接的本机记录")
		return
	}
	h, err := wechatapp.ReadWorkerHistory(r.Context(), worker.runtimeStateDir(), id, batch, after, limit)
	if errors.Is(err, apphost.ErrNotFound) {
		websession.Fail(w, 404, "找不到此批次，请刷新后重新选择")
		return
	}
	if err != nil {
		websession.Fail(w, 503, "无法读取本机交接记录")
		return
	}
	if batch == "" {
		websession.Respond(w, 200, h)
		return
	}
	page := apphost.ReceiptPage{Items: []apphost.Receipt{}, Coverage: "previous_worker_checkpoint", Snapshot: h.Page.Snapshot, NextAfter: h.Page.NextAfter}
	for _, key := range h.Page.Keys {
		row := wechatapp.StoredWorkerReceipt(s.connectionRef(id, h.Account), key, h.Page.Records[key])
		row.Lookup = "handoff_snapshot"
		page.Items = append(page.Items, row)
	}
	websession.Respond(w, 200, page)
}

func (s *stationWechat) ListReceipts(ctx context.Context, id, after string, limit int) (page apphost.ReceiptPage, resultErr error) {
	if !artifactID(id, "wechat-") || after != "" && !identity.ValidPathID(after) || limit < 1 {
		return apphost.ReceiptPage{}, apphost.ErrNotFound
	}
	if stationSurfReceiptKey(after) {
		return s.listSurfShares(ctx, id, after, limit)
	}
	page, resultErr = s.listWorkerAndCrossReceipts(ctx, id, after, limit)
	if resultErr != nil || page.NextAfter != "" {
		return page, resultErr
	}
	room := limit - len(page.Items)
	extra, err := s.listSurfShares(ctx, id, "", max(1, room))
	if err != nil {
		return page, err
	}
	if len(extra.Items) == 0 {
		return page, nil
	}
	page.Coverage += "+" + extra.Coverage
	page.Snapshot = localCheckpointKey(page.Snapshot, extra.Snapshot)
	if room == 0 {
		page.NextAfter = stationSurfReceiptStart
		return page, nil
	}
	page.Items = append(page.Items, extra.Items...)
	page.NextAfter = extra.NextAfter
	return page, nil
}

func (s *stationWechat) listWorkerAndCrossReceipts(ctx context.Context, id, after string, limit int) (page apphost.ReceiptPage, resultErr error) {
	page = apphost.ReceiptPage{Items: []apphost.Receipt{}, Coverage: "current_worker_checkpoint"}
	if !artifactID(id, "wechat-") || after != "" && !identity.ValidPathID(after) || limit < 1 {
		return page, apphost.ErrNotFound
	}
	if stationCrossReceiptKey(after) {
		return s.listCrossMemoryReceipts(ctx, id, after, limit)
	}
	defer func() {
		if resultErr != nil || page.NextAfter != "" {
			return
		}
		room := limit - len(page.Items)
		extra, err := s.listCrossMemoryReceipts(ctx, id, "", max(1, room))
		if err != nil {
			resultErr = err
			return
		}
		if len(extra.Items) == 0 {
			return
		}
		page.Coverage += "+" + extra.Coverage
		page.Snapshot = localCheckpointKey(page.Snapshot, extra.Snapshot)
		if room == 0 {
			page.NextAfter = stationCrossReceiptStart
			return
		}
		page.Items = append(page.Items, extra.Items...)
		page.NextAfter = extra.NextAfter
	}()
	w, account, err := s.deliveryCheckpoint(id)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, apphost.ErrNotFound) {
		return page, nil
	}
	if err != nil {
		return page, err
	}
	if w == nil {
		return page, nil
	}
	rows, err := wechatapp.ReadWorkerDeliveryPage(w.runtimeStateDir(), account, after, limit)
	if err != nil {
		return page, apphost.ErrUnavailable
	}
	page.Snapshot, page.NextAfter = rows.Snapshot, rows.NextAfter
	w.deliveryMu.Lock()
	stops, err := w.deliveryJournal().ReadStops()
	controls, controlErr := w.deliveryJournal().ReadResumes()
	w.deliveryMu.Unlock()
	if err != nil || controlErr != nil {
		return page, apphost.ErrUnavailable
	}
	page.Snapshot = localCheckpointKey(rows.Snapshot, stops, controls)
	for _, key := range rows.Keys {
		row := rows.Records[key]
		receipt := wechatapp.StoredWorkerReceipt(s.connectionRef(id, account), key, row)
		if control, exists := controls[key]; exists {
			receipt.Continuation = wechatapp.ResumeControlView(control)
		}
		_, cancelled := stops[wechatapp.DeliveryStopID(companion.Input{Account: account, Thread: row.Status.ThreadID, TraceID: row.Trace})]
		receipt.CancelRequested = receipt.CancelRequested || cancelled
		page.Items = append(page.Items, receipt)
	}
	return page, nil
}

func (s *stationWechat) ReadReceipt(ctx context.Context, id, key string) (apphost.Receipt, error) {
	if !identity.ValidPathID(key) {
		return apphost.Receipt{}, apphost.ErrNotFound
	}
	if stationCrossReceiptKey(key) {
		return s.readCrossMemoryReceipt(ctx, id, key)
	}
	if stationSurfReceiptKey(key) {
		return s.readSurfShareReceipt(ctx, id, key)
	}
	native, nativeErr := s.WorkerSender(ctx, id)
	if nativeErr != nil && (!errors.Is(nativeErr, apphost.ErrUnavailable) || ctx.Err() != nil) {
		return apphost.Receipt{}, nativeErr
	}
	var w *stationWechatWorker
	var account string
	var err error
	if native != nil {
		account = native.Account()
		w, err = s.worker(id, false)
	} else {
		// The owner can read host-held evidence during a native outage. A
		// missing queue is different from an invalid or foreign checkpoint.
		w, account, err = s.deliveryCheckpoint(id)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, apphost.ErrNotFound) {
			return s.readLegacyReceipt(ctx, id, key, nil)
		}
	}
	if err != nil {
		return apphost.Receipt{}, err
	}
	if w == nil {
		return apphost.Receipt{}, apphost.ErrNotFound
	}
	row, found, err := wechatapp.ReadWorkerDelivery(w.runtimeStateDir(), account, key)
	if err != nil {
		return apphost.Receipt{}, apphost.ErrUnavailable
	}
	if !found {
		return s.readLegacyReceipt(ctx, id, key, native)
	}
	result := wechatapp.StoredWorkerReceipt(s.connectionRef(id, account), key, row)
	wechatapp.LookupWorkerReceipt(ctx, native, row, &result.DeliveryReceipt)
	cancelled, err := w.deliveryCancelled(companion.Input{Account: account, Thread: row.Status.ThreadID, TraceID: row.Trace})
	if err != nil {
		return apphost.Receipt{}, apphost.ErrUnavailable
	}
	result.CancelRequested = result.CancelRequested || cancelled
	w.deliveryMu.Lock()
	controls, err := w.deliveryJournal().ReadResumes()
	w.deliveryMu.Unlock()
	if err != nil {
		return apphost.Receipt{}, apphost.ErrUnavailable
	}
	if control, exists := controls[key]; exists {
		result.Continuation = wechatapp.ResumeControlView(control)
	}
	return result, nil
}
