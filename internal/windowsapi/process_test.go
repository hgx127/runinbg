package windowsapi

import (
	"reflect"
	"strings"
	"testing"
	"unsafe"
)

func TestQuoteWindowsArg(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"plain", "plain"},
		{"hello world", `"hello world"`},
		{"", `""`},
		{`C:\path with spaces\`, `"C:\path with spaces\\"`},
		{`quote"inside`, `"quote\"inside"`},
		{"中文参数", "中文参数"},
		{`slashes\\`, `slashes\\`},
		{`slash space\`, `"slash space\\"`},
	}
	for _, tc := range cases {
		if got := quoteWindowsArg(tc.input); got != tc.want {
			t.Errorf("quoteWindowsArg(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestBuildCommandLinePreservesOrder(t *testing.T) {
	got := BuildCommandLine(`C:\Program Files\app.exe`, []string{"a b", `"quoted"`, `C:\tail\`})
	wantParts := []string{`"C:\Program Files\app.exe"`, `"a b"`, `"\"quoted\""`, `C:\tail\`}
	for _, part := range wantParts {
		if !strings.Contains(got, part) {
			t.Fatalf("command line %q does not contain %q", got, part)
		}
	}
	args := []string{"a", "b", "c"}
	copied := BuildCommandLine("app.exe", args)
	args[0] = "changed"
	if !strings.HasPrefix(copied, "app.exe a b c") {
		t.Fatalf("command line did not preserve original order: %q", copied)
	}
}

func TestExtendedLimitInformationLayout(t *testing.T) {
	if unsafe.Sizeof(extendedLimitInfo{}) != 144 {
		t.Fatalf("extended job limit layout is %d bytes, want 144 on windows/amd64", unsafe.Sizeof(extendedLimitInfo{}))
	}
	if !reflect.DeepEqual([]uintptr{
		unsafe.Offsetof(basicLimitInformation{}.LimitFlags),
		unsafe.Offsetof(extendedLimitInfo{}.IoInfo),
		unsafe.Offsetof(extendedLimitInfo{}.ProcessMemoryLimit),
	}, []uintptr{16, 64, 112}) {
		t.Fatal("Windows Job Object field offsets changed")
	}
}
