package douyindesktop

import (
	"context"
	"os"
	"path/filepath"
	sb "wechat-bot/internal/stationbrowser"
	pub "wechat-bot/internal/workbench/douyinpublication"
)

const syntheticWork = "7350000000000000001"

func fixturePublicationBrowser() pub.Browser {
	log := func(path, what string) string {
		root := filepath.Dir(filepath.Dir(path))
		f, e := os.OpenFile(filepath.Join(root, "publication.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if e != nil {
			panic(e)
		}
		defer f.Close()
		f.WriteString(what + "\n")
		data, _ := os.ReadFile(filepath.Join(root, "scenario"))
		return string(data)
	}
	return pub.Browser{
		Submit: func(ctx context.Context, path string, in sb.CreatorPublicationRequest, guard func() error) (sb.CreatorPublicationResult, error) {
			var result sb.CreatorPublicationResult
			if guard() != nil || in.Submitted || in.MediaPath == "" {
				return result, sb.ErrCreatorPublicationInput
			}
			if data, e := os.ReadFile(in.MediaPath); e != nil || len(data) < 12 {
				return result, sb.ErrCreatorPublicationInput
			}
			if e := os.WriteFile(in.MediaPath, []byte("replace"), 0600); e == nil {
				panic("media was not pinned")
			}
			if e := in.Progress(ctx, "uploading"); e != nil {
				return result, e
			}
			mode := log(path, "upload")
			if mode == "interrupted" {
				return result, sb.ErrCreatorPublicationUpload
			}
			if mode == "hold" {
				<-ctx.Done()
				return result, ctx.Err()
			}
			if e := in.BeforeSubmit(ctx); e != nil {
				return result, e
			}
			result.Submitted = true
			log(path, "post "+in.Visibility+" "+in.Title+" "+in.Body)
			switch mode {
			case "unknown":
				return result, sb.ErrCreatorPublicationUnknown
			case "reject":
				result.Stage = "rejected"
				result.RejectionCode = 501
				return result, sb.ErrCreatorPublicationRejected
			}
			result.RemoteID = syntheticWork
			result.Stage = "accepted"
			return result, nil
		},
		Query: func(ctx context.Context, path, id string, guard func() error) (sb.CreatorPublicationResult, error) {
			if guard() != nil || id != syntheticWork {
				return sb.CreatorPublicationResult{}, sb.ErrCreatorPublicationUnknown
			}
			log(path, "query")
			return sb.CreatorPublicationResult{RemoteID: id, Submitted: true, Published: true}, nil
		},
		Find: func(ctx context.Context, path string, in sb.CreatorPublicationQuery, guard func() error) (sb.CreatorPublicationResult, error) {
			if guard() != nil || in.CreatedAt == "" || in.CreatedBefore == "" || in.Title == "" || in.Visibility == "" || log(path, "find") != "found" {
				return sb.CreatorPublicationResult{}, sb.ErrCreatorPublicationUnknown
			}
			return sb.CreatorPublicationResult{RemoteID: syntheticWork, Submitted: true}, nil
		},
	}
}
