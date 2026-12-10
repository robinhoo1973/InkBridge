package gui

import (
	"fmt"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
)

func TestGuideStartsCompletesAndPersists(t *testing.T) {
	u := newTestUI(t)
	u.app.Preferences().SetInt(guidePrefKey, 0)
	u.startGuide(true)
	if !u.guide.visible {
		t.Fatal("guide did not start")
	}
	if u.guide.progress.Text == "" {
		t.Fatal("guide progress label is empty")
	}
	if !u.guide.card.Visible() {
		t.Fatal("guide card is hidden")
	}
	if u.guideSeen() {
		t.Fatal("starting the guide persisted the seen flag")
	}
	u.guide.finish()
	if u.guide.visible {
		t.Fatal("guide stayed visible after finish")
	}
	if !u.guideSeen() {
		t.Fatal("finishing the guide did not persist the seen flag")
	}
}

func TestGuideSkipsHiddenTargets(t *testing.T) {
	u := newTestUI(t)
	u.app.Preferences().SetInt(guidePrefKey, 0)
	u.kindleChip.Hide()
	if u.customKindle != nil {
		u.customKindle.Hide()
	}
	u.startGuide(true)
	if !u.guide.visible {
		t.Fatal("guide did not start")
	}
	for _, i := range u.guide.active {
		if i == 0 {
			t.Fatal("guide plan still includes the hidden Kindle target")
		}
	}
	if u.guide.target == fyne.CanvasObject(u.kindleChip) {
		t.Fatal("guide highlighted the hidden Kindle target")
	}
	u.guide.finish()
}

func TestGuideAllTargetsMissingDoesNotPersistSeen(t *testing.T) {
	u := newTestUI(t)
	u.app.Preferences().SetInt(guidePrefKey, 0)
	u.kindleChip.Hide()
	if u.customKindle != nil {
		u.customKindle.Hide()
	}
	u.gridBooks = nil
	u.cards = nil
	u.statusActions.Hide()
	u.notesBtn.Hide()
	u.refreshBtn.Hide()
	u.loginChip.Hide()
	u.cloudChip.Hide()
	if u.customLogin != nil {
		u.customLogin.Hide()
	}
	if u.customCloud != nil {
		u.customCloud.Hide()
	}
	u.startGuide(true)
	if u.guide.visible {
		t.Fatal("guide stayed visible without any target")
	}
	if u.guideSeen() {
		t.Fatal("guide persisted seen when no step could be shown")
	}
}

func TestGuideStaticFallbackWhenAnimationsOff(t *testing.T) {
	u := newTestUI(t)
	u.app.Preferences().SetInt(guidePrefKey, 0)
	u.guide.animations = func() bool { return false }
	u.startGuide(true)
	if u.guide.anim != nil {
		t.Fatal("guide started an animation with animations disabled")
	}
	if len(u.guide.pulsers) == 0 {
		t.Fatal("guide did not attach a pulser to the target")
	}
	if u.kindleChip.icon.Translucency == 0 {
		t.Fatal("static fallback did not dim the target icon")
	}
	u.guide.finish()
	if u.guide.watchTicker != nil {
		t.Fatal("guide watcher still running after finish")
	}
	if len(u.guide.pulsers) != 0 {
		t.Fatal("guide pulsers not cleared after finish")
	}
	if u.kindleChip.icon.Translucency != 0 {
		t.Fatal("guide did not restore the target icon opacity")
	}
}

func TestGuidePlanKeepsProgressContiguous(t *testing.T) {
	u := newTestUI(t)
	u.app.Preferences().SetInt(guidePrefKey, 0)
	// No mounted cards means the download step is unavailable.
	u.gridBooks = nil
	u.cards = nil
	u.startGuide(true)
	total := len(u.guide.active)
	if total < 2 {
		t.Fatalf("active steps = %v, want at least 2", u.guide.active)
	}
	wantFirst := fmt.Sprintf("第 1 步，共 %d 步", total)
	if u.guide.progress.Text != wantFirst {
		t.Fatalf("progress = %q, want %q", u.guide.progress.Text, wantFirst)
	}
	u.guide.move(1)
	if u.guide.index != 1 {
		t.Fatalf("index after next = %d, want 1", u.guide.index)
	}
	wantSecond := fmt.Sprintf("第 2 步，共 %d 步", total)
	if u.guide.progress.Text != wantSecond {
		t.Fatalf("progress after next = %q, want %q", u.guide.progress.Text, wantSecond)
	}
	u.guide.move(-1)
	if u.guide.index != 0 {
		t.Fatalf("previous is dead: index = %d", u.guide.index)
	}
	u.guide.finish()
}

func TestGuideLegendStepsBuild(t *testing.T) {
	u := newTestUI(t)
	steps := u.guideSteps()
	if len(steps) != 13 {
		t.Fatalf("guide steps = %d, want 13", len(steps))
	}
	legends := 0
	for _, step := range steps {
		if step.legend == nil {
			continue
		}
		legends++
		if obj := step.legend(u); obj == nil {
			t.Fatalf("step %q returned a nil legend", step.title)
		}
	}
	if legends < 5 {
		t.Fatalf("legend steps = %d, want at least 5", legends)
	}
}

func TestGuideChipPulseScalesAndRestores(t *testing.T) {
	c := newChip("kindledevice", "test", hex("#22c55e"), nil)
	base := c.icon.Translucency
	p := &guideChipPulse{chip: c}
	p.guidePulse(1)
	if c.icon.Translucency <= 0 {
		t.Fatal("chip icon did not dim")
	}
	if c.icon.Size().Width <= c.icon.MinSize().Width {
		t.Fatal("chip icon did not grow")
	}
	p.guidePulseStop()
	if c.icon.Translucency != base {
		t.Fatalf("chip icon translucency = %v, want %v", c.icon.Translucency, base)
	}
}

func TestGuideActionButtonPulseScalesIcon(t *testing.T) {
	b := newActionButton("同步进度", theme.UploadIcon(), nil)
	b.Resize(b.MinSize())
	b.icon.Resize(fyne.NewSize(theme.Size(theme.SizeNameInlineIcon), theme.Size(theme.SizeNameInlineIcon)))
	base := b.icon.Size()
	p := &guideActionPulse{btn: b}
	p.guidePulse(1)
	if b.icon.Size().Width <= base.Width {
		t.Fatal("button icon did not grow")
	}
	p.guidePulseStop()
	if b.icon.Size() != base {
		t.Fatalf("button icon size = %v, want %v", b.icon.Size(), base)
	}
}

func TestGuidePauseResumeKeepsStep(t *testing.T) {
	u := newTestUI(t)
	u.app.Preferences().SetInt(guidePrefKey, 0)
	u.startGuide(true)
	u.guide.move(1)
	step := u.guide.index
	u.guide.Pause()
	if u.guide.visible || !u.guide.paused {
		t.Fatal("pause did not hide the guide")
	}
	u.guide.Resume()
	if !u.guide.visible || u.guide.paused {
		t.Fatal("resume did not restore the guide")
	}
	if u.guide.index != step {
		t.Fatalf("resume moved from step %d to %d", step, u.guide.index)
	}
	u.guide.Stop()
	if u.guideSeen() {
		t.Fatal("stopping the guide persisted the seen flag")
	}
}

func TestAbsolutePositionWalksContainers(t *testing.T) {
	a := container.NewWithoutLayout()
	b := container.NewWithoutLayout()
	target := container.NewWithoutLayout()
	b.Add(target)
	target.Move(fyne.NewPos(7, 9))
	b.Move(fyne.NewPos(10, 20))
	a.Add(b)
	pos, ok := absolutePosition(a, target)
	if !ok {
		t.Fatal("target not found")
	}
	if pos.X != 17 || pos.Y != 29 {
		t.Fatalf("position = %v, want (17,29)", pos)
	}
}
