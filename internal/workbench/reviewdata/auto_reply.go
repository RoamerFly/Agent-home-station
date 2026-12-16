package reviewdata

import "errors"

// AutoReplyModel holds revision identities, never credentials or role text.
type AutoReplyModel struct {
	Config, Station, Persona, Label string
	Inherit                         bool
}

// AutoReplyInput is assembled from a fresh, authenticated notice thread.
type AutoReplyInput struct {
	Model                                       AutoReplyModel
	Owner, Work, ID, Author, Text, Root, Parent string
}

var ErrDraftProtected = errors.New("已有人工或审核草稿")
var ErrFiltered = errors.New("命中过滤词")
