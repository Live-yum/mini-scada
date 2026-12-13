package main

import (
	"bytes"
	"strings"
	"testing"
)

var subcommandNames = []string{"backup", "assets", "outbox", "retention", "imports", "mgp"}

func TestSubcommandsRegistered(t *testing.T) {
	for _, name := range subcommandNames {
		if commands[name] == nil {
			t.Fatalf("缺少子命令 %q", name)
		}
	}
	if len(commands) != len(subcommandNames) {
		t.Fatalf("子命令数量 = %d，期望 %d", len(commands), len(subcommandNames))
	}
}

func TestNoArgsPrintsHelpAndExitsTwo(t *testing.T) {
	var out bytes.Buffer
	if code := dispatch(nil, &out); code != 2 {
		t.Fatalf("退出码 = %d，期望 2", code)
	}
	for _, name := range subcommandNames {
		if !strings.Contains(out.String(), name) {
			t.Fatalf("帮助缺少子命令 %q：\n%s", name, out.String())
		}
	}
}

func TestUnknownSubcommandExitsTwo(t *testing.T) {
	var out bytes.Buffer
	if code := dispatch([]string{"bogus", "extra"}, &out); code != 2 {
		t.Fatalf("退出码 = %d，期望 2", code)
	}
	if !strings.Contains(out.String(), "backup") || !strings.Contains(out.String(), "mgp") {
		t.Fatalf("未知子命令未打印子命令列表：\n%s", out.String())
	}
}

func TestDispatchForwardsArgsAndExitCode(t *testing.T) {
	original := commands["backup"]
	t.Cleanup(func() { commands["backup"] = original })
	var got []string
	commands["backup"] = func(args []string) int {
		got = append([]string(nil), args...)
		return 7
	}
	code := dispatch([]string{"backup", "create", "--db", "x"}, &bytes.Buffer{})
	if code != 7 {
		t.Fatalf("退出码 = %d，期望透传 7", code)
	}
	want := []string{"create", "--db", "x"}
	if len(got) != len(want) {
		t.Fatalf("转发参数 = %v，期望 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("转发参数 = %v，期望 %v", got, want)
		}
	}
}

func TestDispatchEmptyArgsSliceToTool(t *testing.T) {
	original := commands["mgp"]
	t.Cleanup(func() { commands["mgp"] = original })
	seen := false
	commands["mgp"] = func(args []string) int {
		seen = true
		if len(args) != 0 {
			t.Fatalf("子命令后无参数时应转发空切片，得到 %v", args)
		}
		return 3
	}
	if code := dispatch([]string{"mgp"}, &bytes.Buffer{}); code != 3 || !seen {
		t.Fatalf("code=%d seen=%t", code, seen)
	}
}
