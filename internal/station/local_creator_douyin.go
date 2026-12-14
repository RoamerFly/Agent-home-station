package station

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	douyinapp "wechat-bot/connected-apps/douyin/adapter"
	"wechat-bot/internal/apphost"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/stationbrowser"

	"wechat-bot/internal/workbench/creatorledger"
)

var errCreatorRoundProgress = errors.New("正在补齐作品识别记录")

func (c *creatorAutomation) douyinCheck(ctx context.Context, a creatorPlatformAccount) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	owner, err := c.chat.home.applicationOwner()
	if err != nil || owner.ID != a.Owner || owner.FishID != a.Fish || c.chat.stopping.Load() {
		return errLocalDouyinNoticeGrant
	}
	m := c.chat.home.douyinWeb
	record, profile, err := m.noticeProfile(a.Fish, a.Douyin.Revision)
	if err != nil || record != a.Douyin || profile != a.Profile || !record.NoticeAgent {
		return errLocalDouyinNoticeGrant
	}
	return nil
}

func (c *creatorAutomation) collectDouyin(ctx context.Context, db *sql.DB, a creatorPlatformAccount, work string, manual bool) (creatorCommentScan, error) {
	m := c.chat.home.douyinWeb
	if err := c.douyinCheck(ctx, a); err != nil {
		return creatorCommentScan{}, err
	}
	check := func() error { return c.douyinCheck(ctx, a) }
	pages := 2
	if manual {
		pages = stationbrowser.MaxDouyinNoticePages
	}
	request := stationbrowser.DouyinNoticeRequest{Account: a.ID, AllowMarkRead: true, Pages: pages}
	page, err := m.readNotice(ctx, a.Profile, request, check)
	if err != nil {
		if errors.Is(err, stationbrowser.ErrDouyinNoticeAccountChanged) && check() == nil {
			return creatorCommentScan{}, errors.Join(err, m.revokeChangedNoticeAccount(ctx, a.Douyin))
		}
		return creatorCommentScan{}, err
	}
	if err := check(); err != nil {
		return creatorCommentScan{}, err
	}
	if page.Account != a.ID {
		return creatorCommentScan{}, errors.Join(stationbrowser.ErrDouyinNoticeAccountChanged, m.revokeChangedNoticeAccount(ctx, a.Douyin))
	}
	if err := m.captureExecutionRounds(ctx, a.Fish, a.Owner, a.Douyin, page); err != nil {
		return creatorCommentScan{}, err
	}
	scope := localDouyinExecutionScope(a.Fish, a.Owner, a.Douyin)
	events := []creatorComment{}
	for _, item := range page.Items {
		if !validLocalDouyinCommentID(item.ID) || !validLocalDouyinCommentID(item.WorkID) || work != "" && item.WorkID != work {
			continue
		}
		evidence, found, err := m.readExecutionNotice(ctx, scope, item.ID)
		if err != nil {
			return creatorCommentScan{}, err
		}
		if !found {
			continue
		}
		in, _, _, ok := creatorNoticeRelationInput(evidence)
		if !ok || !validDouyinNoticeAccount(evidence.creatorAccount) {
			continue
		}
		observed, _ := time.Parse(time.RFC3339Nano, evidence.round.ObservedAt)
		seen := int64(0)
		if !observed.IsZero() {
			seen = observed.Unix()
		}
		events = append(events, creatorComment{Work: item.WorkID, ID: item.ID, Root: in.TargetID, Time: item.CreatedAt, Seen: seen,
			Author: "抖音互动通知", CanLike: true, CanReply: true})
	}
	return creatorCommentScan{NoticeBatches: page.PagesRead, HasMore: page.HasMore, Progress: page.Progress},
		creatorledger.Collect(ctx, db, a.Scope, events, time.Now())
}

type verifiedCreatorDouyinReply struct {
	Event    creatorComment
	Evidence localDouyinExecutionNoticeEvidence
	Input    localDouyinRoundsInput
	Relation localDouyinRoundRelationResult
	Source   string
}

func creatorNoticeRelationInput(evidence localDouyinExecutionNoticeEvidence) (localDouyinRoundsInput, []stationbrowser.DouyinNoticeCandidate, string, bool) {
	candidates, source, valid := douyinRoundRelationCandidates(evidence.round)
	in := localDouyinRoundsInput{Date: evidence.observedDate, NoticeID: evidence.round.NoticeID, WorkID: evidence.round.WorkID}
	if !valid {
		return in, nil, "", false
	}
	for _, candidate := range candidates {
		if validDouyinRoundRelationTargetPath(candidate.Path) {
			if in.TargetID != "" && in.TargetID != candidate.ID {
				return in, nil, "", false
			}
			if in.TargetID == "" || candidate.Path == "comment.comment.cid" {
				in.TargetID, in.TargetPath = candidate.ID, candidate.Path
			}
		} else if validDouyinRoundRelationRootPath(candidate.Path) && validLocalDouyinCommentID(candidate.ID) {
			if in.RootID != "" && in.RootID != candidate.ID {
				return in, nil, "", false
			}
			in.RootID, in.RootPath = candidate.ID, candidate.Path
		}
	}
	return in, candidates, source, validLocalDouyinCommentID(in.TargetID)
}

func (c *creatorAutomation) creatorDouyinToolSet(a creatorPlatformAccount, auth func(context.Context) error) *localToolSet {
	return &localToolSet{
		publications: c.chat, observations: c.chat.observations, douyinMemoryRequested: true,
		access:             &localWorkspaceAccess{home: c.chat.home, fishID: a.Fish, ownerID: a.Owner},
		douyinMemoryOrigin: auth, creatorNoticeOrigin: auth,
	}
}

func (c *creatorAutomation) advanceDouyin(ctx context.Context, db *sql.DB, a creatorPlatformAccount, setting creatorAutomationSettings, round creatorRound) error {

	m := c.chat.home.douyinWeb
	scope := localDouyinExecutionScope(a.Fish, a.Owner, a.Douyin)
	check := func(guardCtx context.Context) error {
		if err := c.douyinCheck(guardCtx, a); err != nil {
			return err
		}
		return nil
	}
	set := c.creatorDouyinToolSet(a, check)
	notice := localDouyinNoticeProof{record: a.Douyin, profile: a.Profile}
	byWork := map[string][]creatorComment{}
	for _, event := range round.Comments {
		if event.Like == "queued" && creatorledger.ActionEnabled(round.Manual, event.LikeAfter, setting.Likes, time.Now()) ||
			event.Reply == "queued" && (event.Operation != "" || creatorledger.ActionEnabled(round.Manual, event.ReplyAfter, setting.Replies, time.Now())) {
			byWork[event.Work] = append(byWork[event.Work], event)
		}
	}
	for work, events := range byWork {
		verified := []verifiedCreatorDouyinReply{}
		var deferred error
		for _, event := range events {
			// A persisted job is checked directly so the input transcript and
			// target proofs need not be loaded again after an uncertain send.
			wantReply := event.Reply == "queued" && creatorledger.ActionEnabled(round.Manual, event.ReplyAfter, setting.Replies, time.Now())
			wantLike := event.Like == "queued" && creatorledger.ActionEnabled(round.Manual, event.LikeAfter, setting.Likes, time.Now())
			if wantReply && !a.Douyin.RepliesEnabled {
				deferred = errors.New("抖音评论回复许可已关闭")
				wantReply = false
			}
			if event.Reply == "queued" && event.Operation != "" {
				if err := c.continueCreatorDouyinJob(ctx, db, a, event, false, wantReply); err != nil {
					deferred = err
				}
				wantReply = false
			}
			if !wantReply && !wantLike {
				continue
			}
			evidence, found, err := m.readExecutionNotice(ctx, scope, event.ID)
			if err != nil {
				return err
			}
			if !found || evidence.round.WorkID != work {
				if err := creatorledger.SkipComment(ctx, db, a.Scope, event); err != nil {
					return err
				}
				continue
			}
			in, candidates, source, ok := creatorNoticeRelationInput(evidence)
			if !ok {
				if err := creatorledger.SkipComment(ctx, db, a.Scope, event); err != nil {
					return err
				}
				continue
			}
			relation, allowed, err := creatorDouyinRelation(ctx, set, m, a, scope, in, notice, evidence, candidates, source)
			if err != nil {
				deferred = err
				continue
			}
			if !allowed {
				if err := creatorledger.SkipComment(ctx, db, a.Scope, event); err != nil {
					return err
				}
				continue
			}
			event.Text = relation.Text
			event.Root = relation.CID
			if _, err := db.ExecContext(ctx, "UPDATE event SET text=?,root=? WHERE scope=? AND work=? AND id=?", event.Text, event.Root, a.Scope, event.Work, event.ID); err != nil {
				return err
			}
			if wantLike {
				if err := c.likeDouyinRoundComment(ctx, db, a, round, event, relation, evidence.creatorAccount); err != nil {
					deferred = err
				}
			}
			if wantReply {
				shared, e := m.coord.Read(evidence.creatorAccount, work)
				if e != nil {
					deferred = e
					continue
				}
				if state := shared[relation.CID].Reply; state != "" {
					if err := creatorledger.SaveOutcome(ctx, db, a.Scope, event, "reply_state", state); err != nil {
						return err
					}
					continue
				}
				verified = append(verified, verifiedCreatorDouyinReply{Event: event, Evidence: evidence, Input: in, Relation: relation, Source: source})
			}
		}
		if len(verified) == 0 {
			if deferred != nil {
				return deferred
			}
			continue
		}
		if err := c.assembleDouyinRound(ctx, db, a, set, scope, round, verified, notice); err != nil {
			return err
		}
		if deferred != nil {
			return deferred
		}
	}
	return nil
}

func creatorDouyinRelation(ctx context.Context, set *localToolSet, m *localDouyinWebLogin, a creatorPlatformAccount, scope string,
	in localDouyinRoundsInput, notice localDouyinNoticeProof, evidence localDouyinExecutionNoticeEvidence,
	candidates []stationbrowser.DouyinNoticeCandidate, source string) (localDouyinRoundRelationResult, bool, error) {
	relation, _, err := set.readDouyinRoundRelation(ctx, m, a.Douyin, a.Profile, scope, in, notice)
	if err != nil {
		return relation, false, err
	}
	if relation.State != "observed" {
		return relation, false, fmt.Errorf("抖音评论关系暂未核实：%s", relation.StopReason)
	}
	work := evidence.round.WorkID
	policy := localDouyinNoticeReplyProof{NoticeID: evidence.round.NoticeID, NoticeType: evidence.round.Type, NoticeWorkID: work,
		CandidateSource: source, DetailStatus: evidence.round.DetailStatus, TargetPath: in.TargetPath,
		RootPath: in.RootPath, RootCandidateID: in.RootID, Candidates: candidates, WorkID: work, ContextReady: true,
		NoticeCreatorAccount: evidence.creatorAccount, WorksCreatorAccount: evidence.creatorAccount,
		CurrentCreatorAccount: evidence.creatorAccount, Target: localDouyinReplyCommentFromRelation(relation.targetRow)}
	if source == "notice_detail" {
		policy.DetailID, policy.DetailWorkID, policy.DetailCID = evidence.round.NoticeID, work, in.TargetID
	}
	if relation.rootRow != nil {
		root := localDouyinReplyCommentFromRelation(*relation.rootRow)
		policy.Root = &root
	}
	if relation.parentRow != nil {
		parent := localDouyinReplyCommentFromRelation(*relation.parentRow)
		policy.Parent = &parent
	}
	return relation, classifyLocalDouyinNoticeReply(policy).Eligible, nil
}

func (c *creatorAutomation) likeDouyinRoundComment(ctx context.Context, ledger *sql.DB, a creatorPlatformAccount, round creatorRound, event creatorComment, relation localDouyinRoundRelationResult, creatorAccount string) error {
	guard := func() error {
		if err := c.douyinCheck(ctx, a); err != nil {
			return err
		}
		queued, err := creatorledger.ActionQueued(ctx, ledger, a.Scope, round.ID, event, "like_state")
		if err != nil {
			return err
		}
		if !queued {
			return errCreatorRoundActionWithdrawn
		}
		return c.actionAllowed(ctx, ledger, a, round, "like_state", event.LikeAfter)
	}
	if err := guard(); err != nil {
		return err
	}
	action, root := "creator_manual", relation.ReplyID
	if root == "0" {
		root = ""
	}
	if !round.Manual || event.LikeAfter > 0 {
		action = "creator_auto"
	}
	input := localDouyinAutoCommentLikeInput{Action: action, Revision: a.Douyin.Revision, WorkID: event.Work,
		RootCommentID: root, targetComment: relation.CID, beforeWrite: guard}
	state, err := c.douyinLikeTarget(ctx, a.Fish, a.Owner, a.Douyin, creatorAccount, input)
	if err != nil {
		return err
	}
	return creatorledger.SaveOutcome(ctx, ledger, a.Scope, event, "like_state", state)
}

func (c *creatorAutomation) douyinLikeTarget(ctx context.Context, fish, owner string, record localDouyinWebRecord, creatorAccount string, input localDouyinAutoCommentLikeInput) (string, error) {
	m := c.chat.home.douyinWeb
	seen := map[string]bool{}
	for {
		view, _, err := m.autoCommentLikeRun(ctx, fish, owner, input)
		if err != nil {
			return "", err
		}
		if slices.Contains(view.PageCommentIDs, input.targetComment) {
			shared, e := m.coord.Read(creatorAccount, input.WorkID)
			if e != nil {
				return "", e
			}
			switch shared[input.targetComment].Like {
			case "liked":
				return "accepted", nil
			case "uncertain":
				return "uncertain", nil
			case "unliked":
				return "skipped", nil
			}
			db, err := openDouyinAutoCommentLikes(ctx, c.chat.home, fish, false)
			if err != nil {
				return "", err
			}
			defer db.Close()
			access := (&localDouyinWebObservation{home: c.chat.home}).access(fish, owner, record, m.view(record))
			var state string
			err = db.QueryRowContext(ctx, `SELECT state FROM comment_likes WHERE owner=? AND profile=? AND grant=? AND account=? AND work_id=? AND comment_id=?`,
				owner, access.connection.AccountID, douyinWorksCatalogGrant(record), creatorAccount, input.WorkID, input.targetComment).Scan(&state)
			if err != nil {
				return "", err
			}
			if state == "applied" {
				return "accepted", nil
			}
			return "uncertain", nil
		}
		seen[input.Cursor] = true
		if view.NextCursor == "" || seen[view.NextCursor] {
			return "", errors.New("未在抖音评论列表中找到目标评论")
		}
		input.Cursor = view.NextCursor
	}
}

func (c *creatorAutomation) assembleDouyinRound(ctx context.Context, db *sql.DB, a creatorPlatformAccount, set *localToolSet, scope string,
	round creatorRound, verified []verifiedCreatorDouyinReply, notice localDouyinNoticeProof) error {
	m := c.chat.home.douyinWeb
	work, day := verified[0].Event.Work, verified[0].Evidence.observedDate
	// Different first-observation dates can be part of the same 30-minute
	// window. Ownership evidence is pinned again for each notice when queued.
	in := localDouyinRoundsInput{Action: "locate", Date: day, WorkID: work, Pages: 5, PageSize: 20}
	var updated int64
	err := db.QueryRowContext(ctx, "SELECT content,updated FROM work_stage WHERE round=? AND work=? AND day=?", round.ID, work, day).Scan(&in.ContentID, &updated)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && time.Since(time.Unix(updated, 0)) >= 19*time.Minute {
		in.ContentID = ""
	} else if err == nil && in.ContentID == "" {
		in.Resume = true
	}
	if in.ContentID == "" {
		location, _, err := set.locateDouyinRoundWork(ctx, m, a.Douyin, scope, in, notice)
		if err != nil {
			return err
		}
		if location.State == "found" && !slices.Contains(location.Fields, apphost.ObservationComments) ||
			location.State != "found" && (!location.CanResume || location.PagesRead == 0) {
			return fmt.Errorf("抖音本人作品评论入口暂未核实：%s", location.StopReason)
		}
		in.ContentID = location.ContentID
		if _, err := db.ExecContext(ctx, "INSERT INTO work_stage(round,work,day,content,updated) VALUES(?,?,?,?,?) ON CONFLICT(round,work,day) DO UPDATE SET content=excluded.content,updated=excluded.updated",
			round.ID, work, day, in.ContentID, time.Now().Unix()); err != nil {
			return err
		}
		if in.ContentID == "" {
			return errCreatorRoundProgress
		}
	}
	in.AudioPages, in.VisualPages, in.AudioSeconds, in.VisualFrames = 2, 2, 180, 12
	prepared, _, err := set.prepareDouyinRoundWork(ctx, m, a.Douyin, scope, in, notice)
	if err != nil {
		return err
	}
	if !prepared.ContextComplete {
		if prepared.VisualPagesRead+prepared.AudioPagesRead > 0 {
			return errCreatorRoundProgress
		}
		return fmt.Errorf("抖音作品完整音画识别暂不可用：%s", prepared.StopReason)
	}
	// Prime the current, account-bound comment entry the same way as the
	// interactive notice tool. Actual target text comes from exact relation reads.
	_, err = c.chat.observations.Read(ctx, apphost.ObservationInput{AppID: douyinapp.ID,
		ConnectionID: douyinapp.WebReadConnectionID, ContentID: in.ContentID, Field: apphost.ObservationComments, Limit: 20})
	if err != nil {
		return err
	}
	initial, workContext, err := c.douyinRoundSummary(ctx, a, scope, day, work)
	if err != nil {
		return err
	}
	events := make([]creatorComment, 0, len(verified))
	targets := make(map[string]creatorReplyTarget, len(verified))
	for _, value := range verified {
		events = append(events, value.Event)
		targets[value.Event.ID] = douyinCreatorReplyTarget(value.Event.ID, value.Evidence.creatorAccount, value.Relation)
	}
	understandingAccount := a
	understandingAccount.ID = verified[0].Evidence.creatorAccount
	if account, currentWork, _, err := m.creatorWorkEvidence(ctx, a.Fish, a.Owner, work); err == nil && account.ID == understandingAccount.ID {
		workContext.Title, workContext.Description = currentWork.Title, currentWork.Description
		if currentWork.SourceKey == initial.MediaSHA256 && currentWork.Recognition != "" {
			workContext = currentWork
		}
	}
	workContext.OwnerNote, err = readBiliWorkNote(c.chat.home.dataDir, understandingAccount, work)
	if err != nil {
		return errors.New("号主备注暂不可读")
	}
	if err := c.prepareReplies(ctx, db, understandingAccount, workContext, events, targets); err != nil {
		return err
	}
	for i, event := range events {
		if event.Draft == "" {
			continue
		}
		value := verified[i]
		value.Event = event
		current := initial
		if value.Evidence.observedDate != day {
			current, err = m.executionWorkContextPage(ctx, scope, a.Douyin, a.Fish, a.Owner, value.Evidence.observedDate, work, 0, 1, "")
			if err != nil || current.MediaSHA256 != initial.MediaSHA256 || !current.AudioComplete || !current.VisualComplete {
				return errors.New("抖音作品跨日识别记录暂未核对")
			}
		}
		if err := c.createCreatorDouyinJob(ctx, db, a, round, in.ContentID, current, value); err != nil {
			return err
		}
	}
	return nil
}

func (c *creatorAutomation) douyinRoundSummary(ctx context.Context, a creatorPlatformAccount, scope, day, work string) (localDouyinExecutionWorkContext, creatorWorkContext, error) {
	home := c.chat.home
	m := home.douyinWeb
	var first localDouyinExecutionWorkContext
	var value creatorWorkContext
	var visual, audio strings.Builder
	cursor := ""
	for {
		page, err := m.executionWorkContextPage(ctx, scope, a.Douyin, a.Fish, a.Owner, day, work, 0, 20, cursor)
		if err != nil {
			return first, value, err
		}
		if page.RestartRequired || page.Ownership != "verified_own_work" || !page.AudioComplete || !page.VisualComplete || page.SnapshotState != "stable" {
			return first, value, errors.New("抖音作品识别记录变化，请重新读取")
		}
		if cursor == "" {
			first = page
			key := localCheckpointKey("douyin-creator-work-file-v2", page.MediaSHA256, page.CreatorText)
			if existing, err := readCreatorWorkContext(home.dataDir, a, work, key); err == nil {
				return first, existing, nil
			}
			value = creatorWorkContext{WorkID: work, SourceKey: key}
			value.Title, value.Description = douyinCreatorWorkDescription(page.CreatorText)
		}
		for _, item := range page.MediaPages {
			if item.Field == apphost.ObservationVisual && visual.Len() < 32000 {
				fmt.Fprintf(&visual, "%s：%s\n", item.Coverage, item.Text)
			} else if item.Field == apphost.ObservationAudio && audio.Len() < 32000 && strings.TrimSpace(item.Text) != "" {
				fmt.Fprintf(&audio, "%s：%s\n", item.Coverage, item.Text)
			}
		}
		if page.NextCursor == "" {
			value.Recognition, value.Audio = strings.TrimSpace(visual.String()), strings.TrimSpace(audio.String())
			if err := writeCreatorWorkContext(home.dataDir, a, value); err != nil {
				return first, value, err
			}
			return first, value, nil
		}
		if cursor == page.NextCursor {
			return first, value, errors.New("抖音作品识别记录续读位置未前进")
		}
		cursor = page.NextCursor
	}
}

// CreatorText is the saved management-page metadata, including a multiline caption.
func douyinCreatorWorkDescription(text string) (string, string) {
	_, metadata, _ := strings.Cut(text, "\n")
	_, metadata, _ = strings.Cut(metadata, "\n")
	for _, suffix := range []string{"\n平台未提供完整审核或可用状态，暂待核对", "\n平台记录显示审核中"} {
		metadata = strings.TrimSuffix(metadata, suffix)
	}
	if before, after, ok := strings.Cut(metadata, "\n创建时间 "); ok && !strings.Contains(after, "\n") {
		if _, err := time.Parse(time.RFC3339Nano, after); err == nil {
			metadata = before
		}
	}
	title, description, found := strings.Cut(strings.TrimSpace(metadata), "\n简介 ")
	if !found && strings.HasPrefix(metadata, "简介 ") {
		return "", strings.TrimPrefix(metadata, "简介 ")
	}
	return strings.TrimPrefix(title, "标题 "), description
}

func (c *creatorAutomation) createCreatorDouyinJob(ctx context.Context, db *sql.DB, a creatorPlatformAccount, round creatorRound, contentID string,
	current localDouyinExecutionWorkContext, verified verifiedCreatorDouyinReply) error {
	event := verified.Event
	var priorReply bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM event WHERE scope=? AND work=? AND root=? AND id<>?
AND (operation<>'' OR reply_state IN ('accepted','uncertain')))`, a.Scope, event.Work, verified.Relation.CID, event.ID).Scan(&priorReply); err != nil {
		return err
	}
	if priorReply {
		return creatorledger.SaveOutcome(ctx, db, a.Scope, event, "reply_state", "skipped")
	}
	m := c.chat.home.douyinWeb
	accessor := &localDouyinWebObservation{home: c.chat.home}
	access := accessor.access(a.Fish, a.Owner, a.Douyin, m.view(a.Douyin))
	target, ok := accessor.creatorCommentTarget(access, contentID)
	row := verified.Relation.targetRow
	if !ok || target.videoID != verified.Event.Work || target.creatorAccount != verified.Evidence.creatorAccount {
		return errors.New("抖音作品评论入口已变化")
	}
	host, actor, err := c.chat.interactionHost()
	if err != nil {
		return err
	}
	destination, err := host.ResolveTarget(ctx, douyinapp.ID, douyinapp.WebReadConnectionID)
	if err != nil {
		return err
	}
	if err := accessor.saveCommentProof(access, target.videoID, stationbrowser.DouyinComment{ID: row.CID, AuthorID: row.AuthorUID, Text: row.Text}); err != nil {
		return err
	}
	grant, err := (&localWorkspaceAccess{home: c.chat.home, fishID: a.Fish, ownerID: a.Owner}).resolve()
	if err != nil {
		return err
	}
	actor.Authorization = localCheckpointKey(grant)
	actor.RequestKey, ok = localDouyinNoticeReplyRequestKey(a.Fish, a.Owner, verified.Evidence.creatorAccount, verified.Event.ID)
	if !ok {
		return apphost.ErrInteractionDenied
	}
	works, haveWorks := douyinMemorySource(a.Douyin, a.Fish, a.Owner, douyinMemoryWorks)
	comments, haveComments := douyinMemorySource(a.Douyin, a.Fish, a.Owner, douyinMemoryComments)
	if !haveWorks || !haveComments {
		return apphost.ErrInteractionDenied
	}
	origin := localDouyinNoticeReplyOrigin{
		localPublicationOrigin: localPublicationOrigin{Notices: []localPublicationNotice{{AppID: douyinapp.ID, GrantVersion: localNoticeGrantVersion(a.Fish, a.Owner, a.Douyin)}}},
		CreatorRound:           round.ID, Kind: localDouyinNoticeReplyOriginKind, Version: 1, Date: verified.Evidence.observedDate, NoticeID: verified.Event.ID,
		WorkID: target.videoID, CreatorAccount: verified.Evidence.creatorAccount, NoticeEvidenceKey: localDouyinNoticeReplyEvidenceKey(verified.Evidence),
		CandidateSource: verified.Source, TargetPath: verified.Input.TargetPath, TargetID: row.CID, RootPath: verified.Input.RootPath, RootID: verified.Input.RootID,
		ThreadState: verified.Relation.ThreadState, TargetTextSHA: localDouyinNoticeReplyTextSHA(row.Text), TargetAuthorDigest: localDouyinNoticeReplyTextSHA(row.AuthorUID),
		MediaSHA: current.MediaSHA256, CreatorKey: localCheckpointKey("douyin-context-creator-v1", current.CreatorText, current.CreatorCoverage, current.CreatorObservedAt),
		ContextEpoch: current.contextEpoch, ContextGrant: current.contextGrant, WorksScope: works.Scope, CommentsScope: comments.Scope, RecordRevision: a.Douyin.Revision,
	}
	if verified.Relation.parentRow != nil {
		origin.ParentID = verified.Relation.parentRow.CID
		origin.ParentAuthorDigest = verified.Evidence.creatorAccount
		if origin.RootID == "" {
			origin.RootID = verified.Relation.ReplyID
		}
	}
	draft := apphost.InteractionDraft{Target: destination, ContentID: contentID, CommentID: row.CID, Kind: "reply_comment",
		CommentVersion: origin.TargetTextSHA, Text: verified.Event.Draft}
	draft.Origin, _ = json.Marshal(origin)
	project, err := c.chat.projectTools.forFish(a.Fish)
	if err != nil {
		return err
	}
	prior, err := project.store.JobByRequest(ctx, "application/"+douyinapp.ID, actor.Thread, "interaction/"+actor.RequestKey)
	fresh := false
	if err == nil {
		var saved struct {
			Draft apphost.InteractionDraft `json:"draft"`
		}
		var priorOrigin localDouyinNoticeReplyOrigin
		if json.Unmarshal(prior.Arguments, &saved) != nil || json.Unmarshal(saved.Draft.Origin, &priorOrigin) != nil ||
			priorOrigin.NoticeID != origin.NoticeID || priorOrigin.WorkID != origin.WorkID {
			return apphost.ErrInteractionConflict
		}
		if priorOrigin.CreatorRound != round.ID || saved.Draft.Text != draft.Text {
			priorView, err := host.Action(ctx, actor, prior.ID, "status")
			if err == nil && priorView.State == "applied" {
				if err := creatorledger.SaveOutcome(ctx, db, a.Scope, event, "draft", saved.Draft.Text); err != nil {
					return err
				}
				return creatorledger.SaveOutcome(ctx, db, a.Scope, event, "reply_state", "accepted")
			}
			return errors.New("该抖音评论已有原回复作业，请核对原作业回执")
		}
		event.Operation = prior.ID
	} else if errors.Is(err, sql.ErrNoRows) {
		view, err := host.Create(ctx, actor, draft)
		if err != nil {
			return err
		}
		event.Operation, fresh = view.JobID, true
	} else {
		return err
	}
	if err := creatorledger.SaveOutcome(ctx, db, a.Scope, event, "operation", event.Operation); err != nil {
		return err
	}
	return c.continueCreatorDouyinJob(ctx, db, a, event, fresh, true)
}

func (c *creatorAutomation) continueCreatorDouyinJob(ctx context.Context, db *sql.DB, a creatorPlatformAccount, event creatorComment, fresh, allowSubmit bool) error {
	host, actor, err := c.chat.interactionHost()
	if err != nil {
		return err
	}
	perform := func(action string) (apphost.InteractionView, error) {
		if action == "submit" || action == "resume" {
			lane := c.lane(a.App)
			if delay := time.Until(lane.nextWrite); delay > 0 {
				timer := time.NewTimer(delay)
				defer timer.Stop()
				select {
				case <-timer.C:
				case <-ctx.Done():
					return apphost.InteractionView{}, ctx.Err()
				}
			}
			lane.nextWrite = time.Now().Add(time.Duration(6+rand.IntN(10)) * time.Second)
		}
		return host.Action(ctx, actor, event.Operation, action)
	}
	action := "status"
	if fresh {
		action = "submit"
	}
	view, err := perform(action)
	if err != nil {
		return err
	}
	if !fresh && allowSubmit {
		if slices.Contains(view.AvailableActions, "resume") {
			until, _ := time.Parse(time.RFC3339Nano, view.NextAttemptAt)
			if until.After(time.Now()) {
				return errCreatorRoundProgress
			}
			view, err = perform("resume")
		} else if slices.Contains(view.AvailableActions, "submit") {
			view, err = perform("submit")
		}
		if err != nil {
			return err
		}
	}
	state := "uncertain"
	switch view.State {
	case "applied", "succeeded", "completed":
		state = "accepted"
	case "failed", "cancelled":
		state = "failed"
	case "draft", "waiting", "pending", "retry_wait":
		if !allowSubmit && slices.Contains(view.AvailableActions, "submit") {
			return creatorledger.SaveOutcome(ctx, db, a.Scope, event, "reply_state", "skipped")
		}
		if view.NextAttemptAt == "" {
			return fmt.Errorf("抖音回复作业尚未提交：%s", view.Diagnostic)
		}
		return errCreatorRoundProgress
	}
	if view.NextAttemptAt != "" && slices.Contains(view.AvailableActions, "resume") {
		return errCreatorRoundProgress
	}
	return creatorledger.SaveOutcome(ctx, db, a.Scope, event, "reply_state", state)
}

func (c *creatorAutomation) validateDouyinCreatorReply(ctx context.Context, job pluginhost.Job, draft apphost.InteractionDraft, origin localDouyinNoticeReplyOrigin) error {
	if !localDouyinPublicationHex(origin.CreatorRound) {
		return apphost.ErrInteractionDenied
	}
	owner := job.Context.Requester
	fish := job.Context.Account
	grant, err := (&localWorkspaceAccess{home: c.chat.home, fishID: fish, ownerID: owner}).resolve()
	if err != nil || localCheckpointKey(grant) != job.Context.Authorization {
		return apphost.ErrInteractionDenied
	}
	record, _, err := c.chat.home.douyinWeb.noticeState(fish)
	if err != nil || record.NoticeAccount == "" {
		return apphost.ErrInteractionDenied
	}
	scope := localCheckpointKey("creator-automation-v1", fish, owner, douyinapp.ID, record.NoticeAccount)
	db, err := openCreatorLedger(ctx, c.chat.home.dataDir)
	if err != nil {
		return err
	}
	defer db.Close()
	var manual bool
	var state, text string
	var after int64
	err = db.QueryRowContext(ctx, `SELECT r.manual,r.state,e.draft,COALESCE(d.reply_after,0) FROM round r JOIN event e ON e.round=r.id
 LEFT JOIN manual_action_delay d ON d.scope=e.scope AND d.work=e.work AND d.id=e.id
WHERE r.scope=? AND r.id=? AND e.work=? AND e.id=? AND e.reply_state='queued'`,
		scope, origin.CreatorRound, origin.WorkID, origin.NoticeID).Scan(&manual, &state, &text, &after)
	if err != nil || (state != "running" && state != "pending") || text != draft.Text {
		return apphost.ErrInteractionDenied
	}
	return c.actionAllowed(ctx, db, creatorPlatformAccount{App: douyinapp.ID, Fish: fish, Owner: owner, ID: origin.CreatorAccount, Scope: scope},
		creatorRound{Manual: manual}, "reply_state", after)
}
