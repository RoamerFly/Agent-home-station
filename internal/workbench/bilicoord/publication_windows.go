package bilicoord

import (
	"wechat-bot/internal/apphost"
	"wechat-bot/internal/workbench/publicationmedia"
)

func PublicationLocker(base string) apphost.PublicationLocker {
	return publicationmedia.PublicationLocker(base, "bilibili")
}
