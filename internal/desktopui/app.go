package desktopui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ssh-guard/internal/crypto"
	"ssh-guard/internal/privatefile"
	"ssh-guard/internal/sshproxy"
	"ssh-guard/internal/store"
	"ssh-guard/internal/termhighlight"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

const (
	// DefaultScrollbackBytes caps off-heap libghostty-vt scrollback per terminal tab
	// (256 KiB holds ~2,500-3,000 lines while halving per-tab off-heap memory ceiling).
	DefaultScrollbackBytes = 256 * 1024

	// MaxPrivateKeyFileBytes enforces the same 64 KB cap as the previous desktop picker.
	MaxPrivateKeyFileBytes = 64 * 1024

	// Terminal font size defaults and bounds for menu zoom actions.
	DefaultTerminalFontSize float32 = 14
	MinTerminalFontSize     float32 = 10
	MaxTerminalFontSize     float32 = 28
)

// Options configures a native SSH-Guard desktop application instance.
type Options struct {
	DataDir         string
	Language        string
	ScrollbackBytes int
	IdleGuard       *IdleGuard

	// Test / injection hooks (nil uses production defaults).
	DialConn      func(ctx context.Context, addr string) (net.Conn, error)
	PickKeyFn     func() (string, error)
	PickConfigFn  func() (string, error)
	OpenDirFn     func(dir string) error
	OpenURLFn     func(rawURL string) error
	RelaunchFn    func()
	UpdateBackend updateBackend
	SkipLoadVT    bool
}

// App holds the full native desktop state and coordinates vault lifecycle,
// multi-tab Ghostty SSH sessions, queued TOFU/MITM dialogs, and native tables.
type App struct {
	store           *store.Store
	vault           *crypto.Vault
	dataDir         string
	recordingsDir   string
	platform        string
	lang            string
	scrollbackBytes    int
	scrollbackOverride bool
	idle               *IdleGuard
	autoReconnectDelays []time.Duration

	dialConnFn     func(ctx context.Context, addr string) (net.Conn, error)
	pickKeyFn      func() (string, error)
	pickConfigFn   func() (string, error)
	openDirFn      func(dir string) error
	openURLFn      func(rawURL string) error
	relaunchFn     func()
	updateBackend  updateBackend
	skipLoadVT     bool
	loadTerminalFn func() error
	termLoadMu     sync.Mutex
	termLoaded     bool

	win            *mygo.Window
	appMenu        *mygo.Menu
	lastMenuState  menuState
	menuStateReady bool
	theme          *ui.Theme
	uiMu           sync.Mutex // synchronizes headless ui.NewTester frames with background goroutines when win == nil
	uiMuOwned      bool
	shutdownOnce   sync.Once
	teardownWG     sync.WaitGroup

	// Vault / Unlock UI state
	initialized   bool
	unlocked      bool
	unlockPass    string
	unlockConfirm string
	unlockErr     string
	unlockInfo    string
	unlockGen     int
	vaultDialog   *vaultDialog
	unlockEpoch   atomic.Uint64

	// Host inventory & search
	hosts           []store.Host
	hostQuery       string
	hostGroups      []store.HostLabel
	hostTags        []store.HostLabel
	groupFilter     int64
	tagFilter       int64
	bastionFilter   int64
	collapsedGroups map[int64]bool
	hostLabels      hostLabelDialog
	hostImport      *hostImportState
	sshKeys         []store.HostLabel
	sshKeyEditor    *sshKeyEditor
	hostModal       hostFormState
	hostMemory      *hostMemoryDialog
	hostOpen        bool
	quickJump       quickJumpState
	routeDiag       *routeDiagState
	jumpPool        *sshproxy.JumpPool
	jumpServers     map[int64]*jumpServerTree
	jumpEditor      *jumpAssetEditor
	jumpAuthQueue   []*authChallengeDialog
	deleteAsk       bool
	deleteTarget    *store.Host
	closeAllAsk     bool

	// Multi-tab Ghostty terminal workspace
	tabs          []*SessionTab
	activeTab     int
	nextTabSeq    int
	nextLocalSeq  int
	termFontSize   float32
	termPrefs       terminalPreferences
	termPrefsModal  *terminalPrefsDialog
	highlightRules  []termhighlight.CustomRule
	tagHighlightMap map[string]string
	highlightVer    atomic.Uint64
	highlightModal  *highlightRulesDialog
	pastePreview    *pastePreviewDialog
	openURLModal   *openURLDialog
	terminalFind   *terminalFind
	aiEnabled      bool
	aiSettings     *aiSettingsDialog
	aiTerminal     *terminalAI
	aiChat         *aiChatPanel
	aiFailure      *aiFailureReview
	fleet          *fleetDialog
	sampleSlots    sampleSlots
	observation    *observationView
	observations   []*observationView
	observationToasts []string
	recordingSummary *recordingSummaryDialog
	terminalFocus *terminal.Terminal
	snippets      *snippetPanel
	sidebar         sidebarState
	sidebarHidden   bool
	autoHideSidebar bool
	sidebarWidth    float32
	sidebarOverlay  bool
	sidebarDocked   bool
	overlayReturn   *remoteFilePanel
	sidebarResizing bool
	workspaceWidth  float32
	fileWidth           float32
	fileFocus           bool
	fileWorkspace       bool
	fileWorkspaceHeight float32
	forwardPanel   *forwardPanel
	tmux           *tmuxDialog
	tunnelManager  *tunnelDialog
	tunnels        map[int64]*backgroundTunnel
	splitPicker    splitPickerState
	commandPalette *commandPaletteState
	workspaces      []store.Workspace
	workspaceDialog *workspaceDialog
	monitor         *monitorPanel
	history         commandHistoryView
	transfersOpen   bool
	aboutOpen      bool
	update         updateState

	// Queued TOFU / MITM verification modal
	tofuPending *tofuItem
	tofuQueue   []*tofuItem
	tofuOpen    bool
	tofuErr     string
	tofuBusy    bool

	// Audit logs & recordings tables + native streaming .cast replay
	auditOpen             bool
	auditLogs             []store.AuditLog
	auditState            ui.ListState
	auditSearch           auditSearchState
	auditExport           *auditExportDialog
	recordingsOpen        bool
	recordings            []store.Recording
	recState              ui.ListState
	replay                *replayController
	replayOpen            bool
	recordingExport       *recordingExportDialog
	recordingRetention    *recordingRetentionDialog
	recordingCleanup      *recordingCleanupDialog
	recoveryCancel        context.CancelFunc
	recoveryDone          <-chan struct{}
	recordingSweepSignal  chan struct{}
	recordingSweepPending bool
	guardRules            *guardRulesDialog
	recordingMaintenance  chan recordingMaintenanceResult

	// Thread-safe toast queue drained on the UI frame.
	pendingToasts []ui.Toast
	sftpNotices   []string // pending transfer notices held until the vault is unlocked
}

// ResolveDataDir resolves the desktop data directory from SSH_GUARD_DATA_DIR
// or os.UserConfigDir()/SSH-Guard.
func ResolveDataDir() (string, error) {
	if custom := os.Getenv("SSH_GUARD_DATA_DIR"); custom != "" {
		return custom, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "./data", nil
	}
	return filepath.Join(base, "SSH-Guard"), nil
}

// NewApp initializes the SQLite store, zero-trust vault, and desktop UI model.
func NewApp(opts Options) (*App, error) {
	dataDir := opts.DataDir
	if dataDir == "" {
		var err error
		dataDir, err = ResolveDataDir()
		if err != nil {
			return nil, err
		}
	}
	dbPath := filepath.Join(dataDir, "ssh_guard.db")
	recordingsDir := filepath.Join(dataDir, "recordings")

	st, err := store.Open(dbPath)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	_, metaErr := st.GetVaultMeta()
	initialized := !errors.Is(metaErr, store.ErrNotFound)

	scrollback := opts.ScrollbackBytes
	scrollbackOverride := scrollback > 0
	if scrollback <= 0 {
		scrollback = DefaultScrollbackBytes
	}
	idle := opts.IdleGuard
	if idle == nil {
		idle = NewIdleGuard(DefaultIdleTimeout, DefaultMaxLifetime)
	}

	app := &App{
		store:           st,
		vault:           crypto.NewVault(),
		dataDir:         dataDir,
		recordingsDir:   recordingsDir,
		platform:        goruntime.GOOS + "/" + goruntime.GOARCH,
		scrollbackBytes:    scrollback,
		scrollbackOverride: scrollbackOverride,
		idle:               idle,
		dialConnFn:      opts.DialConn,
		pickKeyFn:       opts.PickKeyFn,
		pickConfigFn:    opts.PickConfigFn,
		openDirFn:       opts.OpenDirFn,
		openURLFn:       opts.OpenURLFn,
		relaunchFn:      opts.RelaunchFn,
		updateBackend:   opts.UpdateBackend,
		skipLoadVT:      opts.SkipLoadVT,
		initialized:     initialized,
		termFontSize:    DefaultTerminalFontSize,
		termPrefs:       defaultTerminalPreferences(),
		jumpPool:        sshproxy.NewJumpPool(sshproxy.DefaultJumpPoolIdleGrace),
	}
	if app.openDirFn == nil {
		app.openDirFn = openPathInOS
	}
	if app.openURLFn == nil {
		app.openURLFn = mygo.Shell.OpenExternal
	}
	if app.relaunchFn == nil {
		app.relaunchFn = func() { mygo.App.Relaunch() }
	}
	if app.updateBackend == nil {
		app.updateBackend = newDefaultUpdateBackend()
	}
	if app.pickKeyFn == nil {
		app.pickKeyFn = app.pickPrivateKeyNative
	}
	if app.pickConfigFn == nil {
		app.pickConfigFn = app.pickSSHConfigNative
	}
	app.loadTerminalFn = func() error {
		if err := EnsurePortableRuntime(); err != nil {
			return fmt.Errorf("准备运行库失败: %w", err)
		}
		if err := terminal.Load(); err != nil {
			return fmt.Errorf("加载终端组件失败: %w", err)
		}
		return nil
	}
	app.loadUIPrefs()
	if opts.Language != "" {
		app.lang = normalizeLanguage(opts.Language)
	}
	return app, nil
}

// ensureTerminalRuntime lazily prepares portable native libraries and loads
// libghostty-vt on first SSH connect or .cast replay while keeping startup lean.
func (a *App) ensureTerminalRuntime() error {
	if a.skipLoadVT {
		return nil
	}
	a.termLoadMu.Lock()
	defer a.termLoadMu.Unlock()
	if a.termLoaded {
		return nil
	}
	if a.loadTerminalFn != nil {
		if err := a.loadTerminalFn(); err != nil {
			return err
		}
	}
	a.termLoaded = true
	return nil
}

// Run opens the native MyGo window and blocks until quit; libghostty-vt loads lazily on first terminal use.
func (a *App) Run() error {
	mygo.Theme.SetSource(a.nativeAppearance())
	mygo.App.WhenReady(func() {
		a.appMenu = a.buildAppMenu(goruntime.GOOS)
		a.syncAppMenu()
		mygo.App.SetMenu(a.appMenu)

		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:           "SSH-Guard",
			Width:           1280,
			Height:          820,
			MinWidth:        960,
			MinHeight:       640,
			StateKey:        "ssh-guard-main",
			BackgroundColor: a.windowBackground(),
			Content:         ui.View(a.View),
		})
		a.win.OnClosed(func() {
			a.Shutdown()
		})
	})

	defer a.Shutdown()
	return mygo.App.Run()
}

// runUI dispatches a state mutation onto the main UI thread when a window exists,
// or executes synchronously under uiMu during headless ui.NewTester unit tests.
func (a *App) runUI(fn func()) {
	if a.win != nil {
		a.win.Update(fn)
		return
	}
	a.uiMu.Lock()
	a.uiMuOwned = true
	defer func() {
		a.uiMuOwned = false
		a.uiMu.Unlock()
	}()
	fn()
}

// runUIEpoch dispatches fn onto the UI thread only if unlockEpoch still matches epoch.
// Checking the atomic epoch before touching win.Update or uiMu prevents lock inversion
// when LockVault or Shutdown waits for background teardowns after bumping unlockEpoch.
func (a *App) runUIEpoch(epoch uint64, fn func()) {
	if a.unlockEpoch.Load() != epoch {
		return
	}
	a.runUI(func() {
		if a.unlockEpoch.Load() != epoch {
			return
		}
		fn()
	})
}

func (a *App) awaitTeardownsAndDrain(timeout time.Duration) {
	if a.win == nil && a.uiMuOwned {
		a.uiMuOwned = false
		a.uiMu.Unlock()
		a.awaitTeardowns(timeout)
		if a.jumpPool != nil {
			a.jumpPool.DrainAll()
		}
		a.uiMu.Lock()
		a.uiMuOwned = true
		return
	}
	a.awaitTeardowns(timeout)
	if a.jumpPool != nil {
		a.jumpPool.DrainAll()
	}
}

func (a *App) isDarwin() bool {
	return a.platform == "darwin" || strings.HasPrefix(a.platform, "darwin/")
}

func (a *App) pushToast(title, desc, kind string) {
	a.pendingToasts = append(a.pendingToasts, ui.Toast{
		Title:       title,
		Description: desc,
		Type:        kind,
	})
}

func (a *App) touchActivity() {
	if a.unlocked && a.idle != nil {
		a.idle.Touch()
	}
}

// LockVault tears down all active sessions and replay players, wipes UI secrets
// and the in-memory KEK, writes an audit log entry, and returns to the lock screen.
func (a *App) LockVault(reason string) {
	wasUnlocked := a.unlocked
	a.unlockEpoch.Add(1)
	a.stopBackgroundWork()
	a.closeVaultDialog()
	a.closeRecordingExport()
	a.closeAuditExport()
	a.recordingRetention = nil
	a.recordingCleanup = nil
	a.stopRecordingRecovery()
	a.cancelRouteDiagnostics()
	a.clearJumpServers()
	a.closeQuickJumpModal()
	a.closeHostImport()
	a.closeSSHKeyEditor()
	a.closeGuardRules()
	a.closeSnippetPanel()
	a.splitPicker = splitPickerState{}
	a.closeAllTabs()
	a.resetWorkspaceView()
	a.awaitTeardownsAndDrain(10 * time.Second)
	a.stopReplay()
	a.pendingToasts = nil
	if a.vault != nil {
		a.vault.Lock()
	}
	if a.idle != nil {
		a.idle.Stop()
	}

	a.tofuPending = nil
	a.tofuQueue = nil
	a.tofuOpen = false
	a.tofuErr = ""
	a.tofuBusy = false

	a.hostOpen = false
	a.hostModal.clearSecrets()
	a.deleteAsk = false
	a.deleteTarget = nil
	a.closeAllAsk = false
	a.auditOpen = false
	a.auditLogs = nil
	a.recordingsOpen = false
	a.recordings = nil
	a.hosts = nil
	a.hostQuery = ""
	a.hostGroups = nil
	a.hostTags = nil
	a.sshKeys = nil
	a.groupFilter = 0
	a.tagFilter = 0
	a.bastionFilter = 0
	a.hostLabels = hostLabelDialog{}
	a.termPrefsModal = nil
	a.highlightModal = nil
	a.highlightRules = nil
	a.tagHighlightMap = nil
	a.clearPastePreview()
	a.openURLModal = nil

	a.clearUnlockInputs()
	a.unlocked = false
	if reason != "" {
		a.unlockInfo = reason
	}

	if wasUnlocked && a.store != nil {
		detail := "手动锁定凭证库，内存主密钥已清零"
		if reason != "" {
			detail = reason
		}
		a.store.AddAuditLog(0, "Vault", "VAULT_LOCK", "INFO", "desktop-local", detail)
	}
	if a.store != nil {
		_ = a.store.ShrinkMemory()
	}
	debug.FreeOSMemory()
}

// Shutdown cleanly closes all sessions, terminals, replay players, vault KEK, and DB once.
func (a *App) Shutdown() {
	a.shutdown(false)
}

func (a *App) shutdown(uiLocked bool) {
	a.shutdownOnce.Do(func() {
		log.Println("SSH-Guard Desktop shutting down: closing SSH sessions and wiping in-memory KEK...")
		if a.idle != nil {
			a.idle.Stop()
		}
		needLock := a.win == nil && !uiLocked
		if needLock {
			a.uiMu.Lock()
			a.uiMuOwned = true
		}
		a.update.gen++
		a.unlockEpoch.Add(1)
		a.stopBackgroundWork()
		a.cancelUpdateOp()
		a.closeVaultDialog()
		a.closeRecordingExport()
		a.closeAuditExport()
		a.recordingRetention = nil
		a.recordingCleanup = nil
		a.stopRecordingRecovery()
		a.cancelRouteDiagnostics()
		a.clearJumpServers()
		a.closeQuickJumpModal()
		a.closeHostImport()
		a.closeSSHKeyEditor()
		a.closeGuardRules()
		a.closeSnippetPanel()
		a.closeAllTabs()
		a.resetWorkspaceView()
		a.awaitTeardownsAndDrain(10 * time.Second)
		a.stopReplay()
		if a.vault != nil {
			a.vault.Lock()
		}
		a.clearUnlockInputs()
		a.hostModal.clearSecrets()
		if needLock {
			a.uiMuOwned = false
			a.uiMu.Unlock()
		}
		if a.store != nil {
			_ = a.store.Close()
		}
	})
}

func (a *App) lightAppearance() bool {
	return a.theme != nil && !a.theme.Dark
}

func (a *App) nativeAppearance() mygo.ThemeSource {
	if a.lightAppearance() {
		return mygo.ThemeLight
	}
	return mygo.ThemeDark
}

func (a *App) windowBackground() string {
	bg := a.theme.Background
	return fmt.Sprintf("#%02x%02x%02x", bg.R, bg.G, bg.B)
}

func (a *App) setAppearance(light bool) {
	if a.theme != nil && a.lightAppearance() == light {
		return
	}
	a.theme = newDesktopTheme(light)
	if a.win != nil {
		mygo.Theme.SetSource(a.nativeAppearance())
		_ = a.win.SetBackgroundColor(a.windowBackground())
	}
}

// View is the top-level MyGo native UI frame builder.
func (a *App) View(c *ui.Context) {
	if a.win == nil {
		a.uiMu.Lock()
		a.uiMuOwned = true
		defer func() {
			a.uiMuOwned = false
			a.uiMu.Unlock()
		}()
	}
	defer a.syncAppMenu()
	if a.theme == nil {
		a.theme = newDesktopTheme(false)
	}
	c.SetTheme(a.theme)
	a.drainRecordingMaintenance()
	a.pollObservations(c)

	if len(a.pendingToasts) > 0 {
		for _, toast := range a.pendingToasts {
			c.AddToast(toast)
		}
		a.pendingToasts = a.pendingToasts[:0]
	}

	if !a.unlocked {
		a.renderUnlockView(c)
		a.renderAboutModal(c)
		a.renderVaultDialog(c)
		return
	}

	a.renderWorkspace(c)

	// Native modals rendered above the workspace.
	if a.vaultDialog != nil {
		a.renderVaultDialog(c)
		return
	}
	if a.hostMemory != nil {
		a.renderHostMemory(c)
	} else {
		a.renderHostModal(c)
	}
	a.renderJumpAssetEditor(c)
	a.renderQuickJumpModal(c)
	a.renderWorkspaceDialog(c)
	a.renderHistoryDialog(c)
	a.renderTransferQueue(c)
	a.renderRouteDiagModal(c)
	a.renderAIFailure(c)
	a.renderHostLabels(c)
	a.renderHostImport(c)
	a.renderSSHKeyEditor(c)
	a.renderDeleteHostDialog(c)
	a.renderCloseAllTabsDialog(c)
	a.renderTofuModal(c)
	a.renderGuardConfirmation(c)
	a.renderGuardRules(c)
	a.renderSnippetPanel(c)
	a.renderFleetDialog(c)
	a.renderObservation(c)
	a.renderForwardPanel(c)
	a.renderTmuxDialog(c)
	a.renderTunnelManager(c)
	a.renderSplitPickerModal(c)
	a.renderCommandPalette(c)
	a.renderAuditModal(c)
	a.renderAuditExport(c)
	a.renderRecordingsModal(c)
	a.renderRecordingCleanup(c)
	a.renderRecordingExport(c)
	a.renderRecordingRetention(c)
	a.renderReplayModal(c)
	a.renderTerminalPrefsModal(c)
	a.renderAISettings(c)
	a.renderHighlightRulesModal(c)
	a.renderPastePreviewModal(c)
	a.renderOpenURLModal(c)
	a.renderAboutModal(c)
	a.renderSSHAuthPrompt(c)
}

func (a *App) closeSiblingModals() {
	a.hideObservation()
	a.closeHostMemory()
	a.closeFleet()
	a.closeAIFailure()
	a.closeAIChat()
	a.closeRecordingSummary()
	a.closeTerminalAI()
	a.closeAISettings()
	a.closeTmuxDialog()
	a.tunnelManager = nil
	a.jumpEditor = nil
	a.transfersOpen = false
	a.history.dialog = nil
	a.workspaceDialog = nil
	a.closeTerminalFind()
	a.closeSnippetPanel()
	a.commandPalette = nil
	a.splitPicker = splitPickerState{}
	a.closeGuardRules()
	a.hostOpen = false
	a.hostModal.clearSecrets()
	a.closeQuickJumpModal()
	a.cancelRouteDiagnostics()
	a.hostLabels.open = false
	a.closeHostImport()
	a.closeSSHKeyEditor()
	a.forwardPanel = nil
	a.deleteAsk = false
	a.deleteTarget = nil
	a.closeAllAsk = false
	a.auditOpen = false
	a.auditLogs = nil
	a.closeAuditExport()
	a.recordingsOpen = false
	a.recordings = nil
	a.recordingCleanup = nil
	a.closeRecordingExport()
	a.recordingRetention = nil
	a.stopReplay()
	a.termPrefsModal = nil
	a.highlightModal = nil
	a.clearPastePreview()
	a.openURLModal = nil
	a.aboutOpen = false
}

type uiPrefs struct {
	LightAppearance        bool    `json:"light_appearance,omitempty"`
	Language               string  `json:"language,omitempty"`
	TermFontSize           float32 `json:"term_font_size"`
	SidebarHidden          *bool   `json:"sidebar_hidden,omitempty"`
	SidebarWidth           float32 `json:"sidebar_width,omitempty"`
	TermCopyOnSelect       bool    `json:"term_copy_on_select,omitempty"`
	TermRightClick         string  `json:"term_right_click,omitempty"`
	TermColorScheme        string  `json:"term_color_scheme,omitempty"`
	TermFontFamily         string  `json:"term_font_family,omitempty"`
	TermLineHeight         float32 `json:"term_line_height,omitempty"`
	TermMinContrast        float32 `json:"term_min_contrast,omitempty"`
	TermFontThicken        bool    `json:"term_font_thicken,omitempty"`
	TermFontLigatures      *bool   `json:"term_font_ligatures,omitempty"`
	TermCursorStyle        string  `json:"term_cursor_style,omitempty"`
	TermScrollbackKB       int     `json:"term_scrollback_kb,omitempty"`
	TermNotifyLong         *bool   `json:"term_notify_long_cmd,omitempty"`
	TermAutoReconnect      *bool   `json:"term_auto_reconnect,omitempty"`
	DisableHistory         bool    `json:"disable_history,omitempty"`
	TermHighlightScheme    string  `json:"term_highlight_scheme,omitempty"`
	TermHighlightAltScreen bool    `json:"term_highlight_alt_screen,omitempty"`
}

var uiPrefsTmpSeq atomic.Uint64

func (a *App) uiPrefsPath() string {
	return filepath.Join(a.dataDir, "ui_prefs.json")
}

func (a *App) loadUIPrefs() {
	var prefs uiPrefs
	defer func() { a.setAppearance(prefs.LightAppearance) }()
	a.lang = LangZhCN
	a.termFontSize = DefaultTerminalFontSize
	a.sidebarHidden = false
	a.autoHideSidebar = true
	a.sidebarWidth = defaultSidebarWidth
	a.termPrefs = defaultTerminalPreferences()
	f, err := privatefile.OpenRegular(a.uiPrefsPath())
	if err != nil {
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 8192))
	if err != nil {
		return
	}
	if err := json.Unmarshal(data, &prefs); err != nil {
		prefs = uiPrefs{}
		return
	}
	if prefs.Language != "" {
		a.lang = normalizeLanguage(prefs.Language)
	}
	if prefs.SidebarHidden != nil {
		a.sidebarHidden = *prefs.SidebarHidden
		a.autoHideSidebar = false
	}
	if prefs.SidebarWidth >= minSidebarWidth && prefs.SidebarWidth <= maxSidebarWidth {
		a.sidebarWidth = prefs.SidebarWidth
	}
	size := prefs.TermFontSize
	if size > 0 && !math.IsNaN(float64(size)) && !math.IsInf(float64(size), 0) {
		if size < MinTerminalFontSize {
			size = MinTerminalFontSize
		} else if size > MaxTerminalFontSize {
			size = MaxTerminalFontSize
		}
		a.termFontSize = size
	}
	notifyLong := true
	if prefs.TermNotifyLong != nil {
		notifyLong = *prefs.TermNotifyLong
	}
	autoReconnect := true
	if prefs.TermAutoReconnect != nil {
		autoReconnect = *prefs.TermAutoReconnect
	}
	fontLigatures := true
	if prefs.TermFontLigatures != nil {
		fontLigatures = *prefs.TermFontLigatures
	}
	a.termPrefs = normalizeTerminalPreferences(terminalPreferences{
		CopyOnSelect:       prefs.TermCopyOnSelect,
		RightClick:         prefs.TermRightClick,
		ColorScheme:        prefs.TermColorScheme,
		FontFamily:         prefs.TermFontFamily,
		LineHeight:         prefs.TermLineHeight,
		MinimumContrast:    prefs.TermMinContrast,
		FontThicken:        prefs.TermFontThicken,
		FontLigatures:      fontLigatures,
		CursorStyle:        prefs.TermCursorStyle,
		ScrollbackKB:       prefs.TermScrollbackKB,
		NotifyLongCmd:      notifyLong,
		AutoReconnect:      autoReconnect,
		DisableHistory:     prefs.DisableHistory,
		HighlightScheme:    prefs.TermHighlightScheme,
		HighlightAltScreen: prefs.TermHighlightAltScreen,
	})
}

func (a *App) saveUIPrefs() {
	if a.dataDir == "" {
		return
	}
	_ = os.MkdirAll(a.dataDir, 0o700)
	tp := normalizeTerminalPreferences(a.termPrefs)
	notifyLong := tp.NotifyLongCmd
	autoReconnect := tp.AutoReconnect
	fontLigatures := tp.FontLigatures
	var sidebarHidden *bool
	if !a.autoHideSidebar {
		sidebarHidden = &a.sidebarHidden
	}
	payload, err := json.Marshal(uiPrefs{
		LightAppearance:        a.lightAppearance(),
		Language:               a.language(),
		TermFontSize:           a.terminalFontSize(),
		SidebarHidden:          sidebarHidden,
		SidebarWidth:           a.sidebarWidth,
		TermCopyOnSelect:       tp.CopyOnSelect,
		TermRightClick:         tp.RightClick,
		TermColorScheme:        tp.ColorScheme,
		TermFontFamily:         tp.FontFamily,
		TermLineHeight:         tp.LineHeight,
		TermMinContrast:        tp.MinimumContrast,
		TermFontThicken:        tp.FontThicken,
		TermFontLigatures:      &fontLigatures,
		TermCursorStyle:        tp.CursorStyle,
		TermScrollbackKB:       tp.ScrollbackKB,
		TermNotifyLong:         &notifyLong,
		TermAutoReconnect:      &autoReconnect,
		DisableHistory:         tp.DisableHistory,
		TermHighlightScheme:    tp.HighlightScheme,
		TermHighlightAltScreen: tp.HighlightAltScreen,
	})
	if err != nil {
		return
	}
	tmpPath := filepath.Join(a.dataDir, fmt.Sprintf("ui_prefs.%d.tmp", uiPrefsTmpSeq.Add(1)))
	f, err := privatefile.Create(tmpPath, false)
	if err != nil {
		return
	}
	_, writeErr := f.Write(payload)
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		return
	}
	if err := privatefile.Publish(tmpPath, a.uiPrefsPath(), true); err != nil {
		_ = os.Remove(tmpPath)
	}
}

func (a *App) loadHosts() error {
	hosts, err := a.store.ListHosts()
	if err != nil {
		return err
	}
	groups, err := a.store.ListHostLabels(store.GroupLabel)
	if err != nil {
		return err
	}
	tags, err := a.store.ListHostLabels(store.TagLabel)
	if err != nil {
		return err
	}
	keys, err := a.store.ListSSHKeys()
	if err != nil {
		return err
	}
	bookmarks, err := a.store.ListJumpServerBookmarks()
	if err != nil {
		return err
	}
	a.hosts = hosts
	a.syncJumpServers(bookmarks)
	a.hostGroups = groups
	a.hostTags = tags
	a.sshKeys = keys
	a.syncOpenHostLabels()
	if d:=a.fleet; d!=nil {a.checkFleet(d)}
	a.recheckConversations()
	if d := a.aiTerminal; d != nil {
		a.checkAIReview(d)
	}
	a.reloadHighlightConfig()
	return nil
}

func openPathInOS(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	switch goruntime.GOOS {
	case "darwin":
		return exec.Command("open", dir).Start()
	case "windows":
		return exec.Command("explorer", dir).Start()
	default:
		return exec.Command("xdg-open", dir).Start()
	}
}

func defaultSSHDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	sshDir := filepath.Join(home, ".ssh")
	if info, err := os.Stat(sshDir); err == nil && info.IsDir() {
		return sshDir
	}
	return home
}

func (a *App) pickPrivateKeyNative() (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:          a.win,
		Title:           "选择 SSH 私钥文件 (如 id_ed25519 / id_rsa / *.pem)",
		DefaultPath:     defaultSSHDir(),
		ShowHiddenFiles: true,
	})
	if err != nil {
		return "", err
	}
	if len(paths) == 0 || paths[0] == "" {
		return "", nil
	}
	return readPrivateKeyFile(paths[0])
}

func (a *App) pickCertificateNative() (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:          a.win,
		Title:           "选择 OpenSSH 用户证书文件",
		DefaultPath:     defaultSSHDir(),
		ShowHiddenFiles: true,
	})
	if err != nil {
		return "", err
	}
	if len(paths) == 0 || paths[0] == "" {
		return "", nil
	}
	return readPrivateKeyFile(paths[0])
}

func readPrivateKeyFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.Size() > MaxPrivateKeyFileBytes {
		return "", errors.New("文件超过 64KB，请确认选择的是有效的 SSH 密钥或证书文件")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(data), nil
}
