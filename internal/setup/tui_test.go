package setup

import (
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"llm-provisioner/internal/config"
	"llm-provisioner/internal/env"
	"llm-provisioner/internal/hw"
	"llm-provisioner/internal/sys"
)

func key(s string) tea.KeyMsg {
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	case "up":
		return tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "left":
		return tea.KeyMsg{Type: tea.KeyLeft}
	case "right":
		return tea.KeyMsg{Type: tea.KeyRight}
	case " ":
		return tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

// testUI: a Strix Halo with 124 GiB, a system disk, a second disk and (with dock) an RX 9070 XT.
func testUI(t *testing.T, dock bool) *ui {
	sys.StatePath = filepath.Join(t.TempDir(), "state.json")
	o := config.Defaults()
	h := hw.New(o)
	h.MemGiB, h.MemGiBInt, h.GTT, h.CPUModel, h.CPUThreads, h.Kernel = 124.5, 124, 120, "AMD RYZEN AI MAX+ 395", 32, "6.12.48+deb13-amd64"
	h.Disks = []hw.Disk{{Dev: "/dev/nvme0n1", Model: "Example NVMe 2TB", Role: "system", SizeGB: 2000}, {Dev: "/dev/nvme1n1", Model: "Example NVMe 2TB B", Role: "used", ByID: "/dev/disk/by-id/nvme-Example_Data_2TB", SizeGB: 2000}}
	if dock {
		h.DGPUs = []hw.GPU{{Vendor: "1002", Device: "7550", GFX: "gfx1201", Name: "Navi 48 [RX 9070/9070 XT]", VRAMGiB: 15.9}}
		h.HaveDGPU = true
	}
	u := newUI(&env.Env{O: o, HW: h})
	u.Update(tea.WindowSizeMsg{Width: 150, Height: 44})
	return u
}

func typeKeys(u *ui, s string) {
	for _, r := range s {
		u.Update(key(string(r)))
	}
}

func (u *ui) goSec(t *testing.T, name string) {
	for i, s := range u.secs {
		if s.name == name {
			u.sec, u.focus, u.fld = i, focSecs, 0
			return
		}
	}
	t.Fatalf("no section %s", name)
}

func (u *ui) goField(t *testing.T, label string) *field {
	for i, idx := range u.visible() {
		if strings.TrimSpace(u.secs[u.sec].fields[idx].label) == label {
			u.focus, u.fld = focFields, i
			return &u.secs[u.sec].fields[idx]
		}
	}
	t.Fatalf("no field %q in %s", label, u.secs[u.sec].name)
	return nil
}

func screen(u *ui) string { return ansi.Strip(u.View()) }

// Every field of every section has help and a value; the screen shows the three columns.
func TestSetupEveryFieldHasHelp(t *testing.T) {
	u := testUI(t, true)
	u.s.DataDisk = "/dev/disk/by-id/nvme-Example_Data_2TB" // so the second-disk fields show
	u.s.VLLM, u.s.ComfyUI, u.s.Firewall, u.s.SSHHarden = true, true, true, true
	for si := range u.secs {
		u.sec = si
		for _, idx := range u.visible() {
			f := u.secs[si].fields[idx]
			if f.help == nil || strings.TrimSpace(f.help(u)) == "" {
				t.Errorf("%s / %s: no help", u.secs[si].name, f.label)
			}
			if f.kind == kCheck && f.on(u) == nil || f.kind != kCheck && f.get == nil {
				t.Errorf("%s / %s: no value", u.secs[si].name, f.label)
			}
		}
	}
	u.sec, u.focus = 0, focSecs
	s := screen(u)
	for _, want := range []string{"Sections", "Packages", "Review and apply", "Help: PACKAGES", "[ Apply ]", "[ Update ]", "[ Quit ]", "RX 9070"} {
		if !strings.Contains(s, want) {
			t.Errorf("screen misses %q", want)
		}
	}
}

// GPU memory: auto is all but 4 GB; ←/→ change it by 4 GB; the help gives the page limit.
func TestSetupGPUMemory(t *testing.T) {
	u := testUI(t, false)
	u.goSec(t, "GPU memory, kernel")
	f := u.goField(t, "GPU memory (GB)")
	if f.get(u) != "120 (auto)" {
		t.Fatalf("auto shows %q", f.get(u))
	}
	if h := ansi.Strip(f.help(u)); !strings.Contains(h, "31457280") || !strings.Contains(h, "262144") {
		t.Errorf("help:\n%s", h)
	}
	// arrows outside edit mode navigate: left goes back to the sections and changes nothing
	u.Update(key("left"))
	if u.focus != focSecs || u.s.GTTGiB != "auto" {
		t.Fatalf("left outside edit mode: focus %d gtt %q", u.focus, u.s.GTTGiB)
	}
	u.goField(t, "GPU memory (GB)")
	u.Update(key("enter")) // edit mode
	u.Update(key("left"))
	if u.md != mdEdit || u.s.GTTGiB != "auto" {
		t.Fatalf("edit mode: md %d gtt %q (the value is kept only on Enter)", u.md, u.s.GTTGiB)
	}
	u.Update(key(" "))
	if u.md != mdNone || u.s.GTTGiB != "116" {
		t.Fatalf("done: md %d gtt %q", u.md, u.s.GTTGiB)
	}
	u.Update(key(" "))
	u.Update(key("right"))
	u.Update(key("right"))
	u.Update(key("enter"))
	if u.s.GTTGiB != "116" || u.msg == "" { // 124 is refused (only 124 GiB of RAM)
		t.Fatalf("too much: %q msg %q", u.s.GTTGiB, u.msg)
	}
	// typing digits in edit mode replaces the value; Esc cancels
	u.Update(key("enter"))
	typeKeys(u, "100")
	u.Update(key("esc"))
	if u.s.GTTGiB != "116" {
		t.Fatalf("esc kept %q", u.s.GTTGiB)
	}
	u.Update(key("enter"))
	typeKeys(u, "0")
	u.Update(key("enter"))
	if u.s.GTTGiB != "auto" {
		t.Fatalf("typed 0: %q", u.s.GTTGiB)
	}
	// IOMMU: the three choices with the measured difference
	f = u.goField(t, "IOMMU")
	u.Update(key(" "))
	u.Update(key("right"))
	u.Update(key("enter"))
	if u.s.IOMMU != "pt" || !strings.Contains(ansi.Strip(f.help(u)), "0-19 %") {
		t.Fatalf("iommu %q", u.s.IOMMU)
	}
	// a check box needs no edit mode
	u.goField(t, "Do not edit the boot loader")
	u.Update(key(" "))
	if !u.s.SkipCmdline || u.md != mdNone {
		t.Fatalf("check box: %v md %d", u.s.SkipCmdline, u.md)
	}
}

// The second disk needs a decision before Apply; then Apply reviews and asks proceed y/n (n aborts).
func TestSetupStorageDecisionAndApply(t *testing.T) {
	u := testUI(t, false)
	u.Update(key("a"))
	if u.md == mdConfirmApply || !strings.Contains(u.msg, "second disk") || u.secs[u.sec].name != "Storage" {
		t.Fatalf("apply without a decision: md %d msg %q section %s", u.md, u.msg, u.secs[u.sec].name)
	}
	u.goField(t, "Use it")
	u.Update(key("enter"))
	u.Update(key("right")) // not decided -> no
	u.Update(key("enter"))
	if u.s.DataDisk != "none" || u.needsChoice() != "" {
		t.Fatalf("data_disk %q", u.s.DataDisk)
	}
	u.Update(key("enter"))
	u.Update(key("right")) // -> yes (the disk by id)
	u.Update(key("enter"))
	if u.s.DataDisk != "/dev/disk/by-id/nvme-Example_Data_2TB" {
		t.Fatalf("data_disk %q", u.s.DataDisk)
	}
	u.goField(t, "New filesystem") // blank disk: the filesystem choice shows, default like the system disk
	u.Update(key("a"))
	if u.md != mdConfirmApply {
		t.Fatalf("md %d msg %q", u.md, u.msg)
	}
	s := screen(u)
	for _, want := range []string{"Proceed with the installation?", "format", "ttm.pages_limit=31457280", "Models are not part of setup"} {
		if !strings.Contains(s, want) {
			t.Errorf("review misses %q:\n%s", want, s)
		}
	}
	u.Update(key("n"))
	if u.action != "abort" {
		t.Fatalf("n: action %q", u.action)
	}
	u.action, u.md = "", mdNone
	u.Update(key("a"))
	u.Update(key("y"))
	if u.action != "apply" {
		t.Fatalf("y: action %q", u.action)
	}
}

// Quit with changes asks; Update needs the changes applied or discarded first.
func TestSetupQuitAndUpdate(t *testing.T) {
	u := testUI(t, false)
	u.goSec(t, "Optional")
	u.goField(t, "earlyoom")
	u.Update(key(" "))
	if !u.s.EarlyOOM || len(u.edited()) != 1 {
		t.Fatalf("earlyoom %v edited %v", u.s.EarlyOOM, u.edited())
	}
	u.Update(key("u"))
	if u.md == mdConfirmUpdate || !strings.Contains(u.msg, "apply or discard") {
		t.Fatalf("update with changes: md %d msg %q", u.md, u.msg)
	}
	u.Update(key("q"))
	if u.md != mdQuit {
		t.Fatal("quit with changes did not ask")
	}
	u.Update(key("d"))
	if u.action != "" {
		t.Fatal("discard chose an action")
	}
	u = testUI(t, false)
	u.Update(key("u"))
	u.Update(key("y"))
	if u.action != "update" {
		t.Fatalf("update: %q", u.action)
	}
}

// The external GPU section shows the dock and lets the order be chosen; without a dock it says so.
func TestSetupExternalGPU(t *testing.T) {
	u := testUI(t, true)
	u.goSec(t, "External GPU")
	if s := screen(u); !strings.Contains(s, "RX 9070") || !strings.Contains(s, "gfx1201") {
		t.Fatalf("dock not shown:\n%s", s)
	}
	u.goField(t, "First GPU")
	u.Update(key("enter"))
	u.Update(key("right"))
	u.Update(key("enter"))
	if u.s.GPUFirst != "egpu" {
		t.Fatalf("gpu_first %q", u.s.GPUFirst)
	}
	u = testUI(t, false)
	u.goSec(t, "External GPU")
	if s := screen(u); !strings.Contains(s, "no external GPU connected") {
		t.Fatalf("no-dock text missing:\n%s", s)
	}
	for _, idx := range u.visible() {
		if u.secs[u.sec].fields[idx].label == "First GPU" {
			t.Error("GPU order shown without a dock")
		}
	}
}

// Tab moves sections -> fields -> buttons -> sections; Esc goes back to the sections.
func TestSetupNavigation(t *testing.T) {
	u := testUI(t, false)
	for _, want := range []int{focFields, focApply, focUpdate, focQuit, focSecs} {
		u.Update(key("tab"))
		if u.focus != want {
			t.Fatalf("tab: focus %d want %d", u.focus, want)
		}
	}
	u.Update(key("down"))
	u.Update(key("enter"))
	if u.focus != focFields || u.sec != 1 {
		t.Fatalf("enter into section 2: focus %d sec %d", u.focus, u.sec)
	}
	if title, _ := u.help(); title != "Help: GPU MEMORY (GB)" {
		t.Errorf("help title %q", title)
	}
	u.Update(key("esc"))
	if u.focus != focSecs {
		t.Fatal("esc did not go back")
	}
	u.Update(key("9"))
	if !u.secs[u.sec].review {
		t.Fatalf("9: section %s", u.secs[u.sec].name)
	}
	u.Update(tea.WindowSizeMsg{Width: 110, Height: 40})
	if s := screen(u); !strings.Contains(s, "Help:") {
		t.Errorf("narrow layout has no help:\n%s", s)
	}
}

// An engine check box adds the engine to engines: or takes it off, in EngineList's order.
func TestToggleEngine(t *testing.T) {
	l := toggleEngine(nil, "halobox")
	l = toggleEngine(l, "gufo")
	if strings.Join(l, ",") != "gufo,halobox" {
		t.Fatalf("%v", l)
	}
	if l = toggleEngine(l, "gufo"); strings.Join(l, ",") != "halobox" {
		t.Fatalf("%v", l)
	}
}
