// brugo: a lightweight desktop GUI for Bruno collections (OpenCollection YAML or .bru).
package main

import (
	"flag"
	"fmt"
	"image"
	"image/png"
	"log"
	"os"
	"runtime"
	"runtime/debug"
	"time"

	"gioui.org/app"
	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/hanmuk-oh/brugo/config"
	"github.com/hanmuk-oh/brugo/gui/ui"
	"github.com/hanmuk-oh/brugo/runner"
)

// preferWSLGPU makes Mesa render through the WSL GPU (d3d12) instead of the llvmpipe CPU
// rasterizer, which it otherwise picks under WSLg. ~2x faster frames, ~4x less CPU.
// Opt out with BRUGO_SOFTWARE=1. Must run before the window (and EGL) is created.
func preferWSLGPU() {
	if os.Getenv("BRUGO_SOFTWARE") != "" {
		return
	}
	if os.Getenv("EGL_LOG_LEVEL") == "" {
		os.Setenv("EGL_LOG_LEVEL", "fatal") // silence harmless DRI3/driver-name warnings
	}
	if os.Getenv("GALLIUM_DRIVER") != "" {
		return
	}
	if _, err := os.Stat("/dev/dxg"); err == nil {
		os.Setenv("GALLIUM_DRIVER", "d3d12")
	}
}

func main() {
	preferWSLGPU()
	// The parsed fonts alone are some 90 MB of live heap, which the default GOGC=100 would let
	// garbage double. Collecting at half that costs little: they hold hardly any pointers.
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}
	// Towards this the collector works harder rather than let the heap grow.
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(160 << 20)
	}
	snapshot := flag.String("snapshot", "", "render one frame to this PNG without a window, then exit (for testing)")
	autorun := flag.Bool("autorun", false, "with -snapshot: run the whole collection first")
	sel := flag.String("select", "", "with -snapshot: collection-relative path to select")
	tab := flag.Int("tab", 0, "with -snapshot: 0 body, 1 headers, 2 log, 3 variables")
	size := flag.String("size", "1280x800", "with -snapshot: image size WxH")
	picker := flag.String("picker", "", "with -snapshot: draw the file browser instead: open or new")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: brugo [flags] [COLLECTION_DIR]\n\n"+
			"Searches upward from COLLECTION_DIR (default .) for opencollection.yml or bruno.json.\n"+
			"Env: BRU_BIN (bru executable), BRU_CLI_DIR (@usebruno/cli dir), BRU_NODE (node executable).\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()
	start := "."
	if flag.NArg() > 0 {
		start = flag.Arg(0)
	}

	cfg := config.Load(config.Dir())
	if *snapshot == "" {
		runner.UseBrunoCLI(cfg.Engine == "node")
	}
	engine := runner.NewEngine(runner.BruBin())
	defer engine.Close()

	if *snapshot != "" {
		var w, h int
		if _, err := fmt.Sscanf(*size, "%dx%d", &w, &h); err != nil {
			log.Fatalf("bad -size: %v", err)
		}
		if err := renderSnapshot(engine, start, *snapshot, w, h, *autorun, *sel, ui.Tab(*tab), *picker); err != nil {
			log.Fatal(err)
		}
		return
	}

	go func() {
		w := new(app.Window)
		if err := loop(w, engine, start, cfg); err != nil {
			log.Println(err)
		}
		engine.Close()
		os.Exit(0)
	}()
	app.Main()
}

func loop(w *app.Window, engine *runner.Engine, start string, cfg *config.Config) error {
	th := ui.NewTheme()
	u := ui.New(th, engine, start, w.Invalidate, cfg)
	width, height := 1280, 800
	if cfg.Width > 0 && cfg.Height > 0 {
		width, height = cfg.Width, cfg.Height
	}
	var size image.Point // last windowed size in dp, saved on close
	windowed, focused := true, true
	w.Option(app.Title(u.Title()), app.Size(unit.Dp(width), unit.Dp(height)), app.MinSize(unit.Dp(720), unit.Dp(420)))
	// On Windows the top bar is the title bar, as in VS Code.
	if runtime.GOOS == "windows" && os.Getenv("BRUGO_NATIVE_FRAME") == "" {
		w.Option(app.Decorated(false))
		u.UseOwnFrame()
	}
	title := u.Title()
	var ops op.Ops
	debug := os.Getenv("BRUGO_DEBUG") != ""
	frames, since := 0, time.Now()
	for {
		ev := w.Event()
		u.Handle(ev)
		switch e := ev.(type) {
		case app.DestroyEvent:
			u.SaveSession()
			u.Close()
			if size != (image.Point{}) {
				cfg.Width, cfg.Height = size.X, size.Y
				if err := cfg.Save(); err != nil {
					log.Println("save settings:", err)
				}
			}
			return e.Err
		case app.ConfigEvent:
			if e.Config.Focused && !focused {
				u.Focus()
			}
			focused = e.Config.Focused
			windowed = e.Config.Mode == app.Windowed
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			if windowed && e.Metric.PxPerDp > 0 {
				size = image.Pt(int(float32(e.Size.X)/e.Metric.PxPerDp+0.5), int(float32(e.Size.Y)/e.Metric.PxPerDp+0.5))
			}
			u.Layout(gtx)
			if debug {
				frames++
				if time.Since(since) > 2*time.Second {
					log.Printf("%.1f fps", float64(frames)/time.Since(since).Seconds())
					frames, since = 0, time.Now()
				}
			}
			e.Frame(gtx.Ops)
			if a := u.TakeWindowAction(); a != 0 {
				w.Perform(a)
			}
			if t := u.Title(); t != title {
				title = t
				w.Option(app.Title(t))
			}
		}
	}
}

// renderSnapshot draws the UI offscreen (GPU via EGL) and writes a PNG.
func renderSnapshot(engine *runner.Engine, start, out string, w, h int, autorun bool, sel string, tab ui.Tab, picker string) error {
	win, err := headless.NewWindow(w, h)
	if err != nil {
		return fmt.Errorf("headless window: %w", err)
	}
	defer win.Release()

	u := ui.New(ui.NewTheme(), engine, start, nil, nil)
	if sel != "" {
		u.Select(sel)
	}
	if autorun {
		u.RunAll()
		u.WaitRun()
	}
	u.SetTab(tab)
	draw := u.Layout
	if picker != "" {
		draw = ui.PickerPreview(picker, start)
	}

	var router input.Router
	var ops op.Ops
	frame := func() error {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Now:         time.Now(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(w, h)),
			Source:      router.Source(),
		}
		draw(gtx)
		router.Frame(gtx.Ops)
		return win.Frame(gtx.Ops)
	}
	for range 2 { // second frame sees state settled by the first
		if err := frame(); err != nil {
			return err
		}
	}
	img := image.NewRGBA(image.Rectangle{Max: win.Size()})
	if err := win.Screenshot(img); err != nil {
		return err
	}
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}
