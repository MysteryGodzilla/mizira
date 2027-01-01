// Copyright (C) 2026 MysteryGodzilla
// Part of Mizira, a fork of metald (github.com/B4reMetal/metald)
// SPDX-License-Identifier: GPL-3.0-only

package irc

import (
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/alexschlessinger/pollytool/messages"

	"B4reMetal/metald/internal/core"
)

var (
	// editsWord and backWord point at a picture already there, but not for something in a new one
	// ("a beach like in that picture").
	editsWord = regexp.MustCompile(`(?i)\b(?:edit|restyle)\b`)
	backWord  = regexp.MustCompile(`(?i)\b((?:like|as) (?:in |from )?)?(?:this|that|same|last|latest|previous|earlier) ` +
		`(?:\w+ )?(?:image|picture|pic|photo|drawing|render|one)\b`)
	newWord = regexp.MustCompile(`(?i)\b(?:draw|paint|sketch|(?:image|picture|pic|photo|portrait|drawing)s? of|` +
		`(?:another|new) (?:one|image|picture|pic|photo))\b`)
	newPicture = regexp.MustCompile(`(?i)\bnew (?:one|image|picture|pic|photo)\b`)
)

// mendEditStyle mends a call with a style that restyles a picture but no picture, which the tool could
// only refuse. It gets the picture the request points at, without the style if that isn't what they
// asked for; a request for a new picture loses a style it doesn't name. It returns what it did, or "".
func mendEditStyle(args map[string]any, request string, history []messages.ChatMessage) string {
	style, _ := args["style"].(string)
	image, _ := args["image_url"].(string)
	kind := styleKind(style)
	if image != "" || (kind != "edit" && kind != "edit2") {
		return ""
	}
	reference, _ := args["reference_url"].(string)
	var ours, others []string
	for _, link := range bareLink.FindAllString(request, -1) {
		if link = strings.TrimRight(link, ".,;:!?*"); link == reference {
			continue
		}
		if editable(link) {
			ours = append(ours, link)
		} else {
			others = append(others, link)
		}
	}
	named, takesTwo := saysStyle(request, style), kind == "edit2"
	picture := ""
	switch {
	case len(ours) == 1 && (!takesTwo || len(others) > 0 || reference != ""):
		picture = ours[0]
	case len(ours)+len(others) > 0 && !takesTwo:
		return "" // a picture of their own, or several: the tool says what it can't do with them
	case pointsBack(request), named && !newWord.MatchString(request):
		picture = lastPicture(history)
	}
	if picture != "" {
		args["image_url"] = picture
		// "2anime" is asked for as "anime"; a second picture only goes with its style.
		if !named && reference == "" && !saysStyle(request, strings.TrimPrefix(style, "2")) {
			delete(args, "style")
			return "last picture, without the style"
		}
		return "last picture"
	}
	if !named && newWord.MatchString(request) {
		delete(args, "style")
		return "new picture, without the style"
	}
	return ""
}

// pointsBack reports whether a request is about a picture already there.
func pointsBack(request string) bool {
	if editsWord.MatchString(request) {
		return true
	}
	if newPicture.MatchString(request) {
		return false
	}
	return slices.ContainsFunc(backWord.FindAllStringSubmatch(request, -1), func(m []string) bool { return m[1] == "" })
}

// lastPicture is the link of the newest picture of ours in the conversation, or "".
func lastPicture(history []messages.ChatMessage) string {
	for _, m := range slices.Backward(history) {
		if m.Role != messages.MessageRoleTool && m.Role != messages.MessageRoleAssistant {
			continue
		}
		for _, link := range slices.Backward(bareLink.FindAllString(m.GetContent(), -1)) {
			if link = strings.TrimRight(link, ".,;:!?*"); editable(link) {
				return link
			}
		}
	}
	return ""
}

var (
	bareLink    = regexp.MustCompile(`https?://[^\s<>()\[\]"']+`)
	pictureFile = regexp.MustCompile(`(?i)\.(?:png|jpe?g|webp)$`)
)

// editable reports whether link is a picture the tool may edit: one on IMAGE_EDIT_HOSTS.
func editable(link string) bool {
	u, err := url.Parse(link)
	if err != nil || !pictureFile.MatchString(u.Path) {
		return false
	}
	return slices.ContainsFunc(strings.Split(os.Getenv("IMAGE_EDIT_HOSTS"), ","), func(h string) bool {
		return strings.TrimSpace(h) != "" && strings.EqualFold(strings.TrimSpace(h), u.Hostname())
	})
}

func styleKind(name string) string {
	styles, _ := core.ParseImageStyles(os.Getenv("IMAGE_STYLES"))
	for _, s := range styles {
		if s.Name == name {
			return s.Kind
		}
	}
	return ""
}
