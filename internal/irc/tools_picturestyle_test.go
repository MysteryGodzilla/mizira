// Copyright (C) 2026 MysteryGodzilla
// Part of Mizira, a fork of metald (github.com/B4reMetal/metald)
// SPDX-License-Identifier: GPL-3.0-only

package irc

import (
	"context"
	"strings"
	"testing"

	"github.com/alexschlessinger/pollytool/messages"

	mocktest "B4reMetal/metald/internal/testing"
)

// A restyling style sent without a picture was only ever refused: 27 requests in three months.
func TestARestylingStyleGetsItsPictureOrGoes(t *testing.T) {
	sha := strings.Repeat("a", 64)
	t.Setenv("IMAGE_EDIT_HOSTS", "pics.example.com, files.example.com,")
	t.Setenv("IMAGE_STYLES", "pc98 | draw | 1 | pc98dither | PC-98 art | https://civitai.com/p | "+sha+"\n"+
		"2anime | edit | 1 | 2anime | photo to anime | https://civitai.com/2 | "+sha+"\n"+
		"clay | edit | 1 | Turn it into clay | clay figure | https://huggingface.co/c | "+sha+"\n"+
		"outfitswap | edit2 | 1 | Dress them in the {prompt} in image 2 | outfit swap | https://huggingface.co/o | "+sha+"\n"+
		"angle | edit | 1 | <qma> {prompt} | camera angle | https://huggingface.co/a | "+sha)
	const last, older = "https://pics.example.com/last.png", "https://files.example.com/older.png"
	sys := mocktest.NewMockSystem()
	session, _ := sys.SessionStore.Get("net/#test")
	for _, m := range []messages.ChatMessage{
		{Role: messages.MessageRoleUser, Content: "(nick:bob) draw me"},
		{Role: messages.MessageRoleAssistant, Content: "here you go (" + older + ")."},
		{Role: messages.MessageRoleUser, Content: "(nick:bob) again, and a song"},
		{Role: messages.MessageRoleAssistant, ToolCalls: []messages.ChatMessageToolCall{{ID: "1", Name: "picture"}, {ID: "2", Name: "song"}}},
		{Role: messages.MessageRoleTool, ToolCallID: "1", Content: "url: " + last + "\nposted"},
		{Role: messages.MessageRoleTool, ToolCallID: "2", Content: "url: https://pics.example.com/song.mp3"},
		{Role: messages.MessageRoleAssistant, Content: "both done"},
		{Role: messages.MessageRoleUser, Content: "(nick:alice) look https://pics.example.com/hers.png https://example.net/cat.png"},
	} {
		session.AddMessage(m)
	}
	rec := &argsRecorder{}
	for _, c := range []struct {
		request, style, reference string
		wantStyle, wantImage      string
	}{
		{"wide angle of the last image", "angle", "", "angle", last},
		{"edit the angle to a wide shot", "angle", "", "angle", last},
		{"make the last one anime", "2anime", "", "2anime", last},
		{"edit " + older + " to clay", "clay", "", "clay", older},
		{"same image but in a realistic look", "2anime", "", "", last},
		{"draw the same image but in a realistic look", "2anime", "", "", last},
		{"you need to edit not draw a new image", "2anime", "", "", last},
		{"now do outfitswap with this outfit https://example.net/dress.png", "outfitswap", "https://example.net/dress.png", "outfitswap", last},
		{"edit this " + older + " to this outfit https://example.net/dress.png", "outfitswap", "https://example.net/dress.png", "outfitswap", older},
		{"put the outfit from " + older + " on the last image", "outfitswap", older, "outfitswap", last},
		{"anime style image of bob", "2anime", "", "", ""},
		{"make a photo realistic image of yourself", "2anime", "", "", ""},
		{"draw bob on a beach like in that picture", "2anime", "", "", ""},
		// Left to the tool: it says why not, and she may try once more.
		{"draw bob in clay style", "clay", "", "clay", ""},
		{"wideshot and above", "angle", "", "angle", ""},
		{"turn this picture https://example.net/cat.png into clay", "clay", "", "clay", ""},
	} {
		lastAsked = &askedStore{m: map[string]askedAt{}}
		asked := mocktest.NewMockContext().WithSystem(sys).WithSession(session).WithArgs(strings.Fields(c.request)...)
		args := map[string]any{"prompt": "bob reading", "style": c.style}
		if c.reference != "" {
			args["reference_url"] = c.reference
		}
		NewPicturePeopleTool(rec).Execute(InjectContext(context.Background(), asked), args)
		style, _ := rec.got["style"].(string)
		image, _ := rec.got["image_url"].(string)
		if style != c.wantStyle || image != c.wantImage {
			t.Errorf("%q with %s: style %q, picture %q; want %q, %q", c.request, c.style, style, image, c.wantStyle, c.wantImage)
		}
	}
}

func TestACallThatAlreadyHasItsPictureIsLeftAlone(t *testing.T) {
	t.Setenv("IMAGE_EDIT_HOSTS", "pics.example.com")
	t.Setenv("IMAGE_STYLES", "clay | edit | 1 | Turn it into clay | clay figure | https://huggingface.co/c | "+strings.Repeat("a", 64))
	args := map[string]any{"style": "clay", "image_url": "https://pics.example.com/a.png"}
	if did := mendEditStyle(args, "draw the last image as a sculpture", nil); did != "" || args["style"] != "clay" {
		t.Errorf("changed a call that was fine: %s %v", did, args)
	}
}
