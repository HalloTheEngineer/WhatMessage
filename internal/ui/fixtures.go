//go:build ui

package ui

import (
	"bytes"
	"image"
	stdcolor "image/color"
	"image/png"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

func fixtureAvatarImage() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			shade := stdcolor.RGBA{R: 0x00, G: 0xa8, B: 0x84, A: 0xff}
			if (x/8+y/8)%2 == 0 {
				shade = stdcolor.RGBA{R: 0x00, G: 0x5c, B: 0x4b, A: 0xff}
			}
			img.SetRGBA(x, y, shade)
		}
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, img); err != nil {
		panic(err)
	}
	return buffer.Bytes()
}

// NewFixtureApp builds an entirely offline window with stable timestamps.
// It is intended for offscreen rendering and visual regression checks.
func NewFixtureApp(dark bool) *App {
	app := NewApp("")
	now := time.Date(2026, time.December, 18, 15, 4, 0, 0, time.Local)
	app.now = func() time.Time { return now }
	app.fixtureDark = &dark

	directJID := "11111111111@s.whatsapp.net"
	groupJID := "120363000000000000@g.us"
	app.fixtureAvatarJID = groupJID
	app.fixtureAvatar = fixtureAvatarImage()
	chats := []model.Chat{
		{
			JID: directJID, Name: "Ada Lovelace", Phone: "+1 111 111 1111",
			IsConversation: true, Pinned: true, UnreadCount: 2,
			LastActivityAt: now.Add(-2 * time.Minute), LastMessageAt: now.Add(-2 * time.Minute),
			LastMessagePreview: "The analytical engine notes are ready.",
		},
		{
			JID: groupJID, Name: "Weekend hikers", IsGroup: true, IsConversation: true,
			MutedUntil: now.Add(24 * time.Hour), UnreadCount: 128,
			LastActivityAt: now.Add(-5 * time.Minute), LastMessageAt: now.Add(-5 * time.Minute),
			LastMessageSender: "Mina", LastMessagePreview: "Trailhead at 8?",
		},
		{
			JID: "22222222222@s.whatsapp.net", Name: "Grace Hopper", Phone: "+2 222 222 2222",
			IsConversation: true, LastActivityAt: now.Add(-26 * time.Hour),
			LastMessageAt: now.Add(-26 * time.Hour), LastMessagePreview: "Compiler notes attached",
		},
		{
			JID: "120363000000000001@g.us", Name: "Project Cobol", IsGroup: true, IsConversation: true,
			LastActivityAt: now.Add(-3 * 24 * time.Hour), LastMessageAt: now.Add(-3 * 24 * time.Hour),
			LastMessagePreview: "Build finished",
		},
		{
			JID: "33333333333@s.whatsapp.net", Name: "Directory Contact", Phone: "+3 333 333 3333",
			IsConversation: false,
		},
		{
			JID: "120363000000000002@g.us", Name: "Directory Group", IsGroup: true,
			IsConversation: false,
		},
	}
	app.chatState.SetChats(chats)

	yesterday := now.Add(-24 * time.Hour)
	display := []model.Message{
		{
			ChatJID: groupJID, ID: "fixture-1", SenderJID: directJID, SenderName: "Mina",
			Timestamp: yesterday, Kind: model.KindText, Body: "Does anyone have the trail map?",
		},
		{
			ChatJID: groupJID, ID: "fixture-2", SenderJID: "44444444444@s.whatsapp.net", SenderName: "Jon",
			Timestamp: now.Add(-52 * time.Minute), Kind: model.KindText,
			QuoteID: "fixture-1", QuoteBody: "Does anyone have the trail map?",
			Body: "I’ll bring a printed copy.\nMeet at the north entrance.",
		},
		{
			ChatJID: groupJID, ID: "fixture-3", Timestamp: now.Add(-40 * time.Minute),
			FromMe: true, Kind: model.KindText, Body: "Perfect. I’ll bring water for everyone.",
			Status: model.StatusDelivered,
		},
		{
			ChatJID: groupJID, ID: "fixture-4", Timestamp: now.Add(-20 * time.Minute),
			FromMe: true, Kind: model.KindText, Status: model.StatusRead,
			EditedAt: now.Add(-19 * time.Minute),
			Body: "The forecast looks clear.\n" +
				"We can take the longer ridge route and still be back before dinner.\n" +
				"I’ll share the live location when we start.",
		},
		{
			ChatJID: groupJID, ID: "fixture-5", SenderJID: directJID, SenderName: "Mina",
			Timestamp: now.Add(-10 * time.Minute), Kind: model.KindImage,
		},
		{
			ChatJID: groupJID, ID: "fixture-6", Timestamp: now.Add(-5 * time.Minute),
			FromMe: true, Kind: model.KindText, Body: "Trailhead at 8?", Status: model.StatusFailed,
		},
		{
			ChatJID: groupJID, ID: "fixture-7", SenderJID: directJID, SenderName: "Mina",
			Timestamp: now.Add(-4 * time.Minute), Kind: model.KindText, Body: "Old plan", Revoked: true,
		},
	}
	pageMessages := make([]model.Message, len(display))
	for i := range display {
		pageMessages[len(display)-1-i] = display[i]
	}
	app.convState.Open(groupJID)
	app.convState.SetPage(model.Page{ChatJID: groupJID, Messages: pageMessages, Before: "fixture-cursor", HasOlder: true})
	app.selected = groupJID
	selected := chats[1]
	app.fixtureChat = &selected
	return app
}
