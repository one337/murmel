package richtext

import (
	"strings"
	"testing"
)

// paint is the markup of a text in a colour.
func paint(color, text string) string {
	return `<span foreground="` + color + `" alpha="100%">` + text + "</span>"
}

func TestColorsInMarkup(t *testing.T) {
	for _, tt := range []struct{ name, in, want string }{
		{"as Qt writes it", `a <span style=" color:#ff0000;">b</span> c`, "a " + paint("#ff0000", "b") + " c"},
		{"font element", `<font color="Lime">a</font>`, paint("#00ff00", "a")},
		{"around other formatting", `<span style="color:blue">a <b>b</b> c</span>`, paint("#0000ff", "a") + " <b>" + paint("#0000ff", "b") + "</b> " + paint("#0000ff", "c")},
		{"inside other formatting", `<b>a<span style="color:blue">b</span></b>`, "<b>a" + paint("#0000ff", "b") + "</b>"},
		{"the innermost counts", `<font color="red">a<font color="blue">b</font>c</font>`, paint("#ff0000", "a") + paint("#0000ff", "b") + paint("#ff0000", "c")},
		{"over paragraphs", `<div style="color:red"><p>a</p><p>b</p></div>c`, paint("#ff0000", "a") + "\n" + paint("#ff0000", "b") + "\nc"},
		{"a link keeps its own", `<a href="https://a.b/"><span style="color:#0b8eb2">x</span></a>`, `<a href="https://a.b/">x</a>`},
		{"after a link in a colour", `<font color="red">a <a href="https://a.b/">x</a> b</font>`, paint("#ff0000", "a") + ` <a href="https://a.b/">x</a> ` + paint("#ff0000", "b")},
		{"an address in a colour", `<font color="red">https://a.b/</font>`, `<a href="https://a.b/">https://a.b/</a>`},
		{"no colour", `<span style="color:nonsense">a</span><span style="background-color:red">b</span><span style="color">c</span>`, "abc"},
		{"ends with its element", `<ul style="color:red"><li>a</li></ul>b`, ">• " + paint("#ff0000", "a") + "|b"},
		{"quotes cannot leave the tag", `<span style="color:&quot;&gt;">a</span>`, "a"},
	} {
		if got := outline(Parse(tt.in)); got != tt.want {
			t.Errorf("%s:\n got %q\nwant %q", tt.name, got, tt.want)
		}
	}
	cells := Parse(`<table style="color:red"><tr><td>a</td><td style="color:blue">b</td></tr><tr style="color:lime"><td>c</td><td>d<br/><font color="red">e</font></td></tr></table>f`)
	want := "[" + paint("#ff0000", "a") + "][" + paint("#0000ff", "b") + "][" + paint("#00ff00", "c") + "][" + paint("#00ff00", "d") + "\n" + paint("#ff0000", "e") + "]|f"
	if got := outline(cells); got != want {
		t.Errorf("table:\n got %q\nwant %q", got, want)
	}
	if got := PlainText(Parse(`a <font color="red">b</font>`)[0].Markup); got != "a b" {
		t.Errorf("plain text %q", got)
	}
}

// What the official client writes as a style is shown like the elements.
func TestStylesInMarkup(t *testing.T) {
	span := func(attrs, text string) string { return "<span " + attrs + ">" + text + "</span>" }
	for _, tt := range []struct{ in, want string }{
		{`<span style=" text-decoration: line-through;">a</span> b`, span(`strikethrough="true"`, "a") + " b"},
		{`<span style="text-decoration: underline line-through">a</span>`, span(`underline="single" strikethrough="true"`, "a")},
		{`<span style="font-family:'monospace'">a</span><font face="Courier New">b</font><span style="font-family:Arial">c</span>`, span(`font_family="monospace"`, "ab") + "c"},
		{`<span style="font-weight:600; font-style:italic">a<span style="font-weight:400">b</span></span>`, span(`weight="bold" style="italic"`, "a") + span(`style="italic"`, "b")},
		{`a<span style="vertical-align:super">2</span>`, "a" + span(`font_scale="superscript" baseline_shift="superscript"`, "2")},
		{`<a href="https://a.b/"><span style="text-decoration: underline; color:#0b8eb2; font-size:large">x</span></a>`, `<a href="https://a.b/">` + span(`size="120%"`, "x") + "</a>"},
		{`<span style="font-size:18pt; color:#ff0000">a</span>`, span(`foreground="#ff0000" alpha="100%" size="150%"`, "a")},
		{`<h2 style="margin-top:16px"><b><span style="font-size:x-large">a</span></b></h2>`, "<b><b>" + span(`size="150%"`, "a") + "</b></b>"},
	} {
		if got := markup(Parse(tt.in)); len(got) != 1 || got[0] != tt.want {
			t.Errorf("%s:\n got %q\nwant %q", tt.in, got, tt.want)
		}
	}
}

func TestSizes(t *testing.T) {
	for in, want := range map[string]string{
		`<span style="font-size:12pt">`: "120", `<span style="font-size:10pt">`: "", `<span style="font-size:48pt">`: "150", `<span style="font-size:1pt">`: "80",
		`<span style="font-size:16px">`: "120", `<span style="font-size:90%">`: "90", `<span style="font-size:1.1em">`: "110", `<span style="font-size:1.1rem">`: "110",
		`<span style="font-size:medium">`: "", `<span style="font-size:x-small">`: "80", `<span style="font-size:larger">`: "120",
		`<font size="5">`: "150", `<font size="+1">`: "120", `<font size="-1">`: "80", `<font size="99">`: "150", `<font size="-99">`: "80", `<font size="x">`: "",
		`<big>`: "120", `<small>`: "80", `<h1>`: "150", `<h3>`: "120", `<h4>`: "", `<h6>`: "80",
		`<span style="font-size:0pt">`: "", `<span style="font-size:-5pt">`: "", `<span style="font-size:NaNpt">`: "", `<span style="font-size:Infpt">`: "",
		// The font of the program that wrote a whole document is not meant.
		`<html><head></head><body style="font-family:'Courier'; font-size:8pt; font-weight:600; color:red">`: "",
		// In relation to the text around, which may be larger than shown.
		`<span style="font-size:20pt"><span style="font-size:50%">`: "",
		strings.Repeat("<big>", 2):                                  "150", strings.Repeat("<small>", 200): "80", strings.Repeat("<big>", 200) + `<span style="font-size:10pt">`: "",
	} {
		if want != "" {
			want = `size="` + want + `%"`
		}
		got := markup(Parse(in + "a"))
		if len(got) != 1 || !strings.Contains(got[0], want) || want == "" && strings.Contains(got[0], "size=") {
			t.Errorf("%.80s: %q, want %q", in, got, want)
		}
	}
}

func TestParseColor(t *testing.T) {
	for in, want := range map[string]string{
		"#FF8c00": "#ff8c00", "#f80": "#ff8800", "#80ff8c00": "#ff8c00", "Green": "#008000", " navy ": "#000080",
		"rgb(255, 0, 10)": "#ff000a", "rgba(1,2,3,0.5)": "#010203", "rgb(100% 0% 50%)": "#ff0080", "rgb(300,-5,1.6)": "#ff0002",
		"#00ff0000": "", "rgba(1,2,3,0)": "", "transparent": "", "": "", "#": "", "#12": "", "#ggg": "", "#+12": "", "rgb(1,2)": "", "rgb(a,b,c)": "",
		"rgb(NaN,0,0)": "", "hsl(1,2%,3%)": "", "windowtext": "",
	} {
		if got, ok := parseColor(in); ok != (want != "") || ok && got != want {
			t.Errorf("%q: %q %v, want %q", in, got, ok, want)
		}
	}
}

// Whatever the colour and the background, the text can be read, and it
// keeps its hue.
func TestReadable(t *testing.T) {
	steps := []float64{0, 0.2, 0.5, 0.8, 1}
	var colors []rgb
	for _, r := range steps {
		for _, g := range steps {
			for _, b := range steps {
				colors = append(colors, rgb{r, g, b})
			}
		}
	}
	for _, on := range colors {
		// On a middle tone neither black nor white may reach it.
		if best := max(contrast(rgb{}, on), contrast(rgb{1, 1, 1}, on)); best < minContrast {
			continue
		}
		for _, c := range colors {
			got := readable(c.hex(), on)
			shown, _ := hexColor(got)
			if r := contrast(shown, on); r < minContrast {
				t.Fatalf("%s on %s: %s has %.2f:1", c.hex(), on.hex(), got, r)
			}
			before, _ := hexColor(c.hex())
			if contrast(before, on) >= minContrast && got != c.hex() {
				t.Fatalf("%s on %s: changed to %s without need", c.hex(), on.hex(), got)
			}
		}
	}
	white, dark := rgb{1, 1, 1}, rgb{0.11, 0.11, 0.12}
	for _, tt := range []struct {
		in   string
		on   rgb
		part int // the strongest of red, green, blue
	}{{"#ff0000", dark, 0}, {"#00ff00", white, 1}, {"#0000ff", dark, 2}} {
		got, _ := hexColor(readable(tt.in, tt.on))
		for i := range 3 {
			if i != tt.part && got[i] > got[tt.part]-0.2 {
				t.Errorf("%s became %s", tt.in, got.hex())
			}
		}
	}
	if got := readable("#000000", dark); got != "#ffffff" {
		t.Errorf("black on dark is %s", got)
	}
}

func TestColoredFindsOnlyMarkup(t *testing.T) {
	if colored(Parse(`foreground="#ff0000" <b>x</b>`)[0].Markup) {
		t.Error("a text that looks like a tag is taken for one")
	}
	if m := Parse(`<font color="red">x</font>`)[0].Markup; !colored(m) || strings.Count(m, "<span") != 1 {
		t.Errorf("%q", m)
	}
}
