package adapter

// Only the isolated desktop test overlay installs this transport.
import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"time"
)

type desktopPublicationFixture struct{}

func (desktopPublicationFixture) Exchange(_ context.Context, c OpenCredentials, code string) (publicationOAuthToken, error) {
	if c.ClientID != "fixture-app" || code != "fixture-code" {
		return publicationOAuthToken{}, errors.New("unexpected authorization")
	}
	return publicationOAuthToken{AccessToken: "fixture-access", RefreshToken: "fixture-refresh", ExpiresAt: time.Now().Add(time.Hour), Scopes: []string{"USER_INFO", "ARC_BASE"}}, nil
}
func (f desktopPublicationFixture) Refresh(ctx context.Context, c OpenCredentials, _ string) (publicationOAuthToken, error) {
	return f.Exchange(ctx, c, "fixture-code")
}
func recordFixture(s string) {
	file, err := os.OpenFile("publication.log", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		panic(err)
	}
	defer file.Close()
	fmt.Fprintln(file, s)
}
func (desktopPublicationFixture) Initialize(context.Context, string) (string, error) {
	recordFixture("init")
	return "fixture-stage-private", nil
}
func (desktopPublicationFixture) UploadPart(_ context.Context, _ string, n int64, b []byte) error {
	if os.Remove("fail-next-part") == nil {
		recordFixture("part interrupted")
		return errors.New("synthetic interrupted transfer")
	}
	recordFixture(fmt.Sprintf("part %d %x", n, sha256.Sum256(b)))
	return nil
}
func (desktopPublicationFixture) Complete(context.Context, string) error {
	recordFixture("merge")
	return nil
}
func (desktopPublicationFixture) Post(_ context.Context, _ string, m ArchiveMetadata) (string, error) {
	recordFixture("post " + m.Title)
	if m.Title == "并发投稿" {
		if err := os.WriteFile("posting", nil, 0600); err != nil {
			return "", err
		}
		deadline := time.Now().Add(25 * time.Second)
		for {
			if _, err := os.Stat("finish"); err == nil {
				break
			}
			if time.Now().After(deadline) {
				return "", errors.New("peer timeout")
			}
			time.Sleep(30 * time.Millisecond)
		}
	}
	if m.Title == "回执丢失" {
		return "", errors.New("synthetic lost response")
	}
	return "BV1aB2cD3e4F", nil
}
func (desktopPublicationFixture) View(context.Context, string) (ArchiveStatus, error) {
	recordFixture("view")
	return ArchiveStatus{Published: true}, nil
}
func (desktopPublicationFixture) ListArchives(_ context.Context, in ArchiveListRequest) (ArchiveList, error) {
	if in.Status != "all" || in.PageSize != 10 {
		return ArchiveList{}, errors.New("unexpected list parameters")
	}
	recordFixture(fmt.Sprintf("list %d", in.Page))
	if in.Page == 1 {
		return ArchiveList{Page: 1, PageSize: 10, NextPage: 2, Items: []ArchiveCandidate{{ResourceID: "BV1aB2cD3e4F", Title: "模拟候选稿件"}}}, nil
	}
	return ArchiveList{Page: in.Page, PageSize: 10}, nil
}
func configureDesktopFixture(p *PublicApp) {
	p.publicationOAuth = desktopPublicationFixture{}
	p.verifyPublicationAccount = func(context.Context, OpenCredentials) (string, error) { return "synthetic-open-id-1", nil }
	p.publicationClient = func(OpenCredentials) (publicationTransport, error) { return desktopPublicationFixture{}, nil }
}
