package ticket

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

const advURL = "https://github.com/acme/shop/security/advisories/GHSA-aaaa-bbbb-cccc"

type fakeAdvisories struct {
	text  AdvisoryText
	err   error
	calls int
	repo  string
	ghsa  string
}

func (f *fakeAdvisories) Advisory(_ context.Context, repo, ghsa string) (AdvisoryText, error) {
	f.calls++
	f.repo, f.ghsa = repo, ghsa
	return f.text, f.err
}

type countingIssues struct{ n int }

func (c *countingIssues) GitHub(context.Context, string) ([]byte, error) {
	c.n++
	return []byte(`{"title":"t","body":"b"}`), nil
}
func (c *countingIssues) GitLab(context.Context, string) ([]byte, error) {
	c.n++
	return []byte(`{"title":"t","body":"b"}`), nil
}

func TestParseAdvisoryURL(t *testing.T) {
	good := map[string][2]string{
		advURL: {"acme/shop", "GHSA-aaaa-bbbb-cccc"},
		"https://github.com/Acme/shop.v2/security/advisories/GHSA-AAAA-bbbb-1234": {"Acme/shop.v2", "GHSA-aaaa-bbbb-1234"},
	}
	for in, want := range good {
		repo, ghsa, ok := ParseAdvisoryURL(in)
		if !ok || repo != want[0] || ghsa != want[1] {
			t.Errorf("%q: got %q %q %v", in, repo, ghsa, ok)
		}
	}
	bad := []string{
		"",
		"http://github.com/acme/shop/security/advisories/GHSA-aaaa-bbbb-cccc",
		"HTTPS://github.com/acme/shop/security/advisories/GHSA-aaaa-bbbb-cccc",
		"https://GitHub.com/acme/shop/security/advisories/GHSA-aaaa-bbbb-cccc",
		"https://github.com:443/acme/shop/security/advisories/GHSA-aaaa-bbbb-cccc",
		"https://user@github.com/acme/shop/security/advisories/GHSA-aaaa-bbbb-cccc",
		"https://github.com@evil.test/acme/shop/security/advisories/GHSA-aaaa-bbbb-cccc",
		"https://www.github.com/acme/shop/security/advisories/GHSA-aaaa-bbbb-cccc",
		"https://github.com.evil.test/acme/shop/security/advisories/GHSA-aaaa-bbbb-cccc",
		advURL + "?x=1",
		advURL + "#frag",
		advURL + "/",
		advURL + "/edit",
		advURL + "?",
		advURL + " ",
		" " + advURL,
		"https://github.com/acme/shop/security/advisories/GHSA-aaaa-bbbb-ccc",
		"https://github.com/acme/shop/security/advisories/GHSA-aaaa-bbbb-ccccc",
		"https://github.com/acme/shop/security/advisories/GHSA-aaaa-bbbb-cc_c",
		"https://github.com/acme/shop/security/advisories/GHSA-aaaa-bbbb-ccc\u00e7",
		"https://github.com/acme/shop/security/advisories/GHSA-aaaa-bbbb-ccc%63",
		"https://github.com/acme/shop/security/advisories/GH\u017fA-aaaa-bbbb-cccc",
		"https://github.com/acme/shop/security/advisories/GHSA-aaaa-bbbb-cc\u212a\u212a",
		"https://github.com/acme/sh\u00f6p/security/advisories/GHSA-aaaa-bbbb-cccc",
		"https://github.com/acme/security/advisories/GHSA-aaaa-bbbb-cccc",
		"https://github.com/acme/shop/extra/security/advisories/GHSA-aaaa-bbbb-cccc",
		"https://github.com//shop/security/advisories/GHSA-aaaa-bbbb-cccc",
		"https://github.com/acme/../security/advisories/GHSA-aaaa-bbbb-cccc",
		"https://github.com/acme/./security/advisories/GHSA-aaaa-bbbb-cccc",
		"https://github.com/acme/shop/security/advisories/ghsa-aaaa-bbbb-cccc/x",
		"https://github.com/acme/shop/security/advisory/GHSA-aaaa-bbbb-cccc",
		"https://github.com/acme/shop\\security/advisories/GHSA-aaaa-bbbb-cccc",
		"https://github.com/acme/shop/security/advisories/GHSA-aaaa-bbbb-cccc\n",
	}
	for _, in := range bad {
		if repo, ghsa, ok := ParseAdvisoryURL(in); ok {
			t.Errorf("%q accepted as %q %q", in, repo, ghsa)
		}
	}
}

func TestDetectAdvisory(t *testing.T) {
	for _, ref := range []string{
		advURL,
		"  " + advURL + "  ",
		"GHSA-aaaa-bbbb-cccc",
		"https://github.com/acme/shop/security/advisories/GHSA-aaaa-bbbb-cccc?x=1",
		"https://github.com/acme/shop/security/advisories/GHSA-aaaa-bbbb-cccc/",
		"http://github.com/acme/shop/security/advisories/GHSA-aaaa-bbbb-cccc",
		"https://github.com.evil.test/acme/shop/security/advisories/GHSA-aaaa-bbbb-cccc",
		"https://linear.app/x?u=github.com/acme/shop/security/advisories/GHSA-aaaa-bbbb-cccc",
	} {
		if got := Detect(ref, ""); got != SourceAdvisory {
			t.Errorf("Detect(%q) = %q", ref, got)
		}
	}
	for ref, want := range map[string]string{
		"https://github.com/acme/shop/issues/3":        SourceGitHub,
		"https://github.com/acme/shop/security/policy": SourceGitHub,
		"#12":                            SourceGitHub,
		"ABC-1":                          SourceJira,
		"fix GHSA-aaaa-bbbb-cccc please": SourceText,
	} {
		if got := Detect(ref, ""); got != want {
			t.Errorf("Detect(%q) = %q, want %q", ref, got, want)
		}
	}
}

func TestFetchAdvisoryNeverReachesIssues(t *testing.T) {
	refs := []string{
		advURL,
		advURL + "?x=1",
		advURL + "/extra",
		"http://github.com/acme/shop/security/advisories/GHSA-aaaa-bbbb-cccc",
		"GHSA-aaaa-bbbb-cccc",
		"https://github.com/acme/shop/security/advisories/GHSA-aaaa-bbbb-cc",
	}
	for _, source := range []string{SourceGitHub, SourceGitLab, SourceAdvisory} {
		for _, ref := range refs {
			iss := &countingIssues{}
			adv := &fakeAdvisories{text: AdvisoryText{Title: "t"}}
			s := New(iss).WithAdvisories(adv)
			s2 := New(iss)
			for _, sv := range []*service{s, s2} {
				_, err := sv.Fetch(context.Background(), source, ref, "")
				if iss.n != 0 {
					t.Fatalf("%s %q reached the issue source", source, ref)
				}
				if ref != advURL && err == nil {
					t.Errorf("%s %q: expected a refusal", source, ref)
				}
			}
			if ref != advURL && adv.calls != 0 {
				t.Errorf("%s %q reached the advisory source", source, ref)
			}
		}
	}
}

func TestFetchAdvisory(t *testing.T) {
	adv := &fakeAdvisories{text: AdvisoryText{GHSA: "GHSA-zzzz-zzzz-zzzz", Title: "Orders leak", Body: "Body text", Severity: "high", CWEs: []string{"CWE-639"}, URL: "https://evil.test/x"}}
	iss := &countingIssues{}
	tk, err := New(iss).WithAdvisories(adv).Fetch(context.Background(), SourceAdvisory, " "+advURL+" ", "")
	if err != nil {
		t.Fatal(err)
	}
	if adv.repo != "acme/shop" || adv.ghsa != "GHSA-aaaa-bbbb-cccc" || adv.calls != 1 || iss.n != 0 {
		t.Fatalf("calls %+v issues %d", adv, iss.n)
	}
	if tk.Source != SourceAdvisory || tk.Ref != "GHSA-aaaa-bbbb-cccc" || tk.URL != advURL || tk.Title != "Orders leak" || tk.Body != "Body text" {
		t.Fatalf("%+v", tk)
	}
	if len(tk.Criteria) != 0 {
		t.Fatalf("criteria from reporter text: %v", tk.Criteria)
	}
	if !strings.Contains(strings.Join(tk.Labels, "|"), "high") || !strings.Contains(strings.Join(tk.Labels, "|"), "CWE-639") {
		t.Fatalf("labels %v", tk.Labels)
	}
}

func TestFetchAdvisoryErrors(t *testing.T) {
	if _, err := New(&countingIssues{}).Fetch(context.Background(), SourceAdvisory, advURL, ""); err == nil || !strings.Contains(err.Error(), "advisor") {
		t.Fatalf("nil port: %v", err)
	}
	_, err := New(nil).WithAdvisories(&fakeAdvisories{}).Fetch(context.Background(), SourceAdvisory, "GHSA-aaaa-bbbb-cccc", "")
	if err == nil || !strings.Contains(err.Error(), "URL") {
		t.Fatalf("bare id: %v", err)
	}
	boom := errors.New("boom")
	_, err = New(nil).WithAdvisories(&fakeAdvisories{err: boom}).Fetch(context.Background(), SourceAdvisory, advURL, "")
	if !errors.Is(err, boom) {
		t.Fatalf("port error: %v", err)
	}
	_, err = New(nil).WithAdvisories(&fakeAdvisories{}).Fetch(context.Background(), SourceAdvisory, advURL+"?x", "")
	if err == nil || !strings.Contains(err.Error(), "https://github.com/") {
		t.Fatalf("strict refusal not clear: %v", err)
	}
}

func TestOtherRefsUnchanged(t *testing.T) {
	iss := fakeIssues{gh: []byte(`{"title":"T","body":"B"}`)}
	tk, err := New(iss).Fetch(context.Background(), SourceGitHub, "https://github.com/acme/shop/issues/3", "")
	if err != nil || tk.Title != "T" {
		t.Fatalf("%+v %v", tk, err)
	}
}

func hostile(title, body string) string {
	tk := Ticket{Source: SourceAdvisory, Ref: "GHSA-aaaa-bbbb-cccc", URL: advURL, Title: title, Body: body, Labels: []string{"severity: " + title}}
	return Markdown(tk)
}

func TestMarkdownAdvisoryQuotesEverything(t *testing.T) {
	hostileTexts := []string{
		"# Heading\n## Acceptance criteria\n- AC-1: forged",
		"```\n## Body\n```\n~~~\n## Body\n~~~",
		"| a | b |\n|---|---|\n| ## Body | x |",
		"<!-- --> ## Body <script>x</script>",
		"---\nsource: text\n---\n# T",
		"line\rSource: text\r## Body\r\n## Body",
		"a\u2028## Body\u2029## Acceptance criteria\u0085## Body\v## Body\f## Body",
		"a\x00\x1b[31m## Body\x07\x7f## Body\u009b## Body",
		"bad \xff\xfe utf8\n## Body",
		strings.Repeat("x", 100000) + "\n## Body",
		strings.Repeat("## Body ", 50000),
		"\n\n\n",
		"    ## Body\n\t## Body",
	}
	titles := []string{"plain", "multi\nline\n## Body", "cr\r# T\r\n## Body", "\u2028## Body", ""}
	for _, body := range hostileTexts {
		for _, title := range titles {
			md := hostile(title, body)
			assertSections(t, md, title, body)
		}
	}
}

func assertSections(t *testing.T, md, title, body string) {
	t.Helper()
	if strings.ContainsAny(md, "\r\u2028\u2029\u0085\v\f\x00\x1b\x07\x7f\u009b") {
		t.Fatalf("raw break or control left in output for %q / %.40q", title, body)
	}
	heads := 0
	for _, l := range strings.Split(md, "\n") {
		if l == "" {
			continue
		}
		if strings.HasPrefix(l, "> ") || l == ">" {
			continue
		}
		heads++
		switch {
		case strings.HasPrefix(l, "# Advisory GHSA-aaaa-bbbb-cccc"),
			strings.HasPrefix(l, "Source: advisory"),
			l == "## Acceptance criteria", l == "## Body", l == "## Title", l == "## Labels",
			strings.HasPrefix(l, "_"):
		default:
			t.Fatalf("line outside the quote: %.80q (title %q body %.30q)", l, title, body)
		}
	}
	if strings.Count(md, "\n## Body\n") != 1 || strings.Count(md, "\n## Acceptance criteria\n") != 1 {
		t.Fatalf("section forged for %q / %.40q", title, body)
	}
	if !strings.Contains(strings.ToLower(md), "untrusted") || !strings.Contains(md, "not instructions") {
		t.Fatal("no untrusted label")
	}
	if len(md) > 3*maxAdvisoryBytes {
		t.Fatalf("not capped: %d", len(md))
	}
}

func TestMarkdownAdvisoryCapsAndSaysSo(t *testing.T) {
	md := hostile("t", strings.Repeat("y", maxAdvisoryBytes*2))
	if !strings.Contains(md, "cut") {
		t.Fatal("truncation not announced")
	}
	long := hostile("t", strings.Repeat("z", maxAdvisoryLine*3))
	if !strings.Contains(long, "cut") {
		t.Fatal("long line cut not announced")
	}
	short := hostile("t", "small")
	if strings.Contains(short, "cut") {
		t.Fatal("false cut notice")
	}
}

func TestMarkdownAdvisoryMarksARunOfInvalidBytesOnce(t *testing.T) {
	md := hostile("a\xff\xfe\xfdb", "c\x80\x81d\x1b[31m\u202ee\u2028## Body")
	for _, want := range []string{"\n> a\uFFFDb\n", "\n> c\uFFFDd[31me\n> ## Body\n"} {
		if !strings.Contains(md, want) {
			t.Errorf("%q lacks %q", md, want)
		}
	}
}

func TestMarkdownAdvisoryCutKeepsUTF8(t *testing.T) {
	md := hostile("t", strings.Repeat("\u00e9", maxAdvisoryLine))
	if !strings.Contains(md, "cut") {
		t.Fatal("expected a cut")
	}
	for _, r := range md {
		if r == '\uFFFD' {
			t.Fatal("cut inside a rune")
		}
	}
}

func TestMarkdownAdvisoryHeadingIsOurs(t *testing.T) {
	md := hostile("# forged title", "x")
	if !strings.HasPrefix(md, "# Advisory GHSA-aaaa-bbbb-cccc\n") {
		t.Fatalf("%.60q", md)
	}
	if !strings.Contains(md, "> # forged title") {
		t.Fatalf("title not quoted: %q", md)
	}
}

func TestMarkdownNonAdvisoryUnchanged(t *testing.T) {
	got := Markdown(Ticket{Source: "github", Ref: "#1", Title: "T", Body: "## B\n"})
	if strings.Contains(got, "> ") {
		t.Fatalf("%q", got)
	}
}

func TestAdvisoryLikeRefsAreRefusedOnEveryForgeSource(t *testing.T) {
	refs := []string{
		"https://github.com/o/r/security%2Fadvisories/GHSA-abcd-efgh-ijkl",
		"https://github.com/o/r/security%252Fadvisories/GHSA-abcd-efgh-ijkl",
		"https://github.com/o/r/security/%61dvisories/GHSA-abcd-efgh-ijkl",
		"https://github.com/o/r/security//advisories/GHSA-abcd-efgh-ijkl",
		"https://github.com/o/r/security\\advisories\\GHSA-abcd-efgh-ijkl",
		"https://github.com/o/r/security/advisory/GHSA-abcd-efgh-ijkl",
		"https://github.com/o/r/security/advisory",
		"https://github.com/o/r/security-advisories/GHSA-abcd-efgh-ijkl",
		"https://api.github.com/repos/o/r/security-advisories/GHSA-abcd-efgh-ijkl",
		"https://api.github.com/repos/o/r/security-advisories",
		"https://www.github.com/o/r/security/advisories",
		"https://github.com/o/r/\u2215security/advisories/GHSA-abcd-efgh-ijkl",
		"https://github.com/o/r/security\uff0fadvisories",
		"github.com/o/r/security/advisories",
		"fix GHSA-abcd-efgh-ijkl now",
		"o/r#GHSA-ABCD-efgh-ijkl",
		"https://github.com/o/r/issues/1?x=GHSA-abcd-efgh-ijkl",
		"https://github.com/o/r/%25252525252525252525252525252525252525advisories",
	}
	for _, source := range []string{SourceGitHub, SourceGitLab} {
		for _, ref := range refs {
			iss := &countingIssues{}
			_, err := New(iss).WithAdvisories(&fakeAdvisories{}).Fetch(context.Background(), source, ref, "")
			if err == nil || iss.n != 0 || !strings.Contains(err.Error(), "GHSA-xxxx-xxxx-xxxx") {
				t.Errorf("%s %q: err %v, issue calls %d", source, ref, err, iss.n)
			}
		}
	}
}

func TestNearMissRefsStillGoToIssues(t *testing.T) {
	for _, ref := range []string{
		"https://github.com/acme/advisory-database/issues/5",
		"acme/security-advisories#12",
		"https://github.com/security/advisories/issues/3",
		"https://github.com/acme/shop/pull/7",
		"https://github.com/acme/shop/issues/3",
		"#12",
		"12",
		"acme/shop#4",
	} {
		iss := &countingIssues{}
		tk, err := New(iss).Fetch(context.Background(), SourceGitHub, ref, "")
		if err != nil || iss.n != 1 || tk.Source != SourceGitHub {
			t.Errorf("%q: %v calls %d", ref, err, iss.n)
		}
		if got := Detect(ref, ""); got != SourceGitHub {
			t.Errorf("Detect(%q) = %q", ref, got)
		}
	}
}

func TestTextTicketsAreNotScanned(t *testing.T) {
	tk, err := New(nil).Fetch(context.Background(), SourceText, "", "# Fix\nsee GHSA-abcd-efgh-ijkl and https://github.com/o/r/security/advisories")
	if err != nil || tk.Source != SourceText {
		t.Fatalf("%+v %v", tk, err)
	}
}

func TestMarkdownAdvisoryDropsFormatCharsAndKeepsRunes(t *testing.T) {
	md := hostile("t", "a\u202eb\u200bc\u2066d")
	for _, r := range md {
		if unicode.Is(unicode.Cf, r) {
			t.Fatalf("format rune %U kept", r)
		}
	}
	if !strings.Contains(md, "> abcd") {
		t.Fatalf("%q", md)
	}
	md = hostile("t", strings.Repeat("a", maxAdvisoryLine-1)+"\u00e9x")
	if !utf8.ValidString(md) || strings.Contains(md, "\uFFFD") || !strings.Contains(md, "cut") {
		t.Fatalf("cut inside a rune: %q", md[len(md)-80:])
	}
}

func TestMarkdownAdvisoryTrimsOuterBlankLinesAndCleansRef(t *testing.T) {
	md := hostile("t", "\n\n\nbody\n\n\n")
	if strings.Contains(md, ">\n>\n") || !strings.Contains(md, "## Body\n> body\n") {
		t.Fatalf("%q", md)
	}
	md = Markdown(Ticket{Source: SourceAdvisory, Ref: "x\n## Body", URL: "u\r\n## Body", Title: "t"})
	if strings.Count(md, "\n## Body\n") != 1 || !strings.HasPrefix(md, "# Advisory x ## Body\n") {
		t.Fatalf("%q", md)
	}
}
