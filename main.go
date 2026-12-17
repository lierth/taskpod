package main

import (
	_ "embed"
	"fmt"
	"log"

	"github.com/egoist/mygo"
)

//go:embed resources/tray.png
var trayMark []byte

var trayAction = mygo.NewEvent[string]("trayAction")

type appShell struct {
	service   *TaskService
	window    *mygo.Window
	tray      *mygo.Tray
	trayTitle string
	policy    mygo.ActivationPolicy
	quitting  bool
}

func (a *appShell) showWindow() {
	if a.window == nil {
		return
	}
	if a.window.IsMinimized() {
		a.window.Restore()
	}
	a.window.Show()
	a.window.Focus()
}

func (a *appShell) toggleWindow() {
	if a.window == nil {
		return
	}
	if a.window.IsVisible() && !a.window.IsMinimized() {
		a.window.Hide()
		return
	}
	a.showWindow()
}

func trayStatus(sum TraySummary) string {
	line := fmt.Sprintf("定时 %d", sum.ActiveCount)
	if sum.RunningCount > 0 {
		line += fmt.Sprintf(" · 运行中 %d", sum.RunningCount)
	}
	if sum.ManualCount > 0 {
		line += fmt.Sprintf(" · 手动 %d", sum.ManualCount)
	}
	if sum.PausedCount > 0 {
		line += fmt.Sprintf(" · 暂停 %d", sum.PausedCount)
	}
	if sum.ErrorCount > 0 {
		line += fmt.Sprintf(" · 异常 %d", sum.ErrorCount)
	}
	return line
}

func (a *appShell) buildTrayMenu() *mygo.Menu {
	sum := a.service.GetSummary()
	tasks := a.service.ListTasks()
	open := func(action string) func(*mygo.MenuItem, *mygo.Window) {
		return func(*mygo.MenuItem, *mygo.Window) {
			a.showWindow()
			if action != "" {
				if err := trayAction.Emit(a.window, action); err != nil {
					log.Printf("tray %s: %v", action, err)
				}
			}
		}
	}
	icon, err := mygo.NewMenuIcon(trayMark, true)
	if err != nil {
		log.Printf("tray menu icon: %v", err)
	}
	items := []*mygo.MenuItem{
		{Label: "打开 TaskPod", Icon: icon, Subtitle: trayStatus(sum), Click: open("")},
		{Label: "新建 / 导入任务…", Accelerator: "CmdOrCtrl+N", Click: open("create")},
		mygo.Separator(),
	}

	// Quick-run list (up to 5 non-archived tasks).
	var quickItems []*mygo.MenuItem
	for _, t := range tasks {
		if t.Status == StatusArchived {
			continue
		}
		taskID := t.ID
		label := fmt.Sprintf("运行：%s", t.Name)
		quickItems = append(quickItems, &mygo.MenuItem{
			Label:    label,
			Disabled: t.IsRunning,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				go func() {
					if err := a.service.RunTaskNow(taskID); err != nil {
						log.Printf("tray run task %s: %v", taskID, err)
					}
				}()
			},
		})
		if len(quickItems) >= 5 {
			break
		}
	}
	if len(quickItems) > 0 {
		items = append(items, quickItems...)
		items = append(items, mygo.Separator())
	}

	if sum.ActiveCount+sum.PausedCount+sum.ErrorCount > 0 {
		items = append(items,
			&mygo.MenuItem{Label: "全部暂停", Disabled: sum.ActiveCount == 0, Click: func(*mygo.MenuItem, *mygo.Window) {
				go a.runBatch(a.service.PauseAllTasks)
			}},
			&mygo.MenuItem{Label: "全部恢复", Disabled: sum.PausedCount+sum.ErrorCount == 0, Click: func(*mygo.MenuItem, *mygo.Window) {
				go a.runBatch(a.service.ResumeAllTasks)
			}},
			mygo.Separator(),
		)
	}
	return mygo.NewMenu(append(items,
		&mygo.MenuItem{Label: "设置…", Accelerator: "CmdOrCtrl+,", Click: open("settings")},
		&mygo.MenuItem{Label: "检查更新…", Click: open("update")},
		mygo.Separator(),
		&mygo.MenuItem{Label: "退出 TaskPod", Role: mygo.RoleQuit},
	))
}

func (a *appShell) runBatch(run func() error) {
	if err := run(); err != nil {
		log.Printf("tray batch: %v", err)
	}
}

func (a *appShell) syncTray() {
	cfg := a.service.GetSettings()
	desiredPolicy := mygo.ActivationPolicyRegular
	if cfg.ShowInMenuBar {
		desiredPolicy = mygo.ActivationPolicyAccessory
	}
	if desiredPolicy != a.policy {
		a.policy = desiredPolicy
		mygo.App.SetActivationPolicy(desiredPolicy)
		if desiredPolicy == mygo.ActivationPolicyRegular {
			a.showWindow()
		}
	}

	if !cfg.ShowInMenuBar {
		if a.tray != nil {
			a.tray.Destroy()
			a.tray = nil
			a.trayTitle = ""
		}
		a.showWindow()
		return
	}

	sum := a.service.GetSummary()
	if a.tray == nil {
		tray, err := mygo.NewTray(mygo.TrayOptions{
			ID:             "taskpod",
			Icon:           trayMark,
			IconIsTemplate: true,
			ToolTip:        "TaskPod",
			Menu:           a.buildTrayMenu(),
		})
		if err != nil {
			log.Printf("create tray: %v", err)
			return
		}
		a.tray = tray
		a.tray.OnClick(func() {
			a.toggleWindow()
		})
	} else {
		a.tray.SetMenu(a.buildTrayMenu())
	}

	a.tray.SetToolTip("TaskPod · " + trayStatus(sum))
	nextTitle := ""
	if sum.ErrorCount > 0 {
		nextTitle = fmt.Sprintf("!%d", sum.ErrorCount)
	}
	if nextTitle != a.trayTitle {
		a.trayTitle = nextTitle
		a.tray.SetTitle(nextTitle)
	}
}

func main() {
	mygo.App.SetName("TaskPod")
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}

	service, err := newTaskService()
	if err != nil {
		log.Fatalf("init task service: %v", err)
	}
	mygo.Bind(service)

	shell := &appShell{service: service}
	if service.GetSettings().ShowInMenuBar {
		shell.policy = mygo.ActivationPolicyAccessory
	} else {
		shell.policy = mygo.ActivationPolicyRegular
	}
	mygo.App.SetActivationPolicy(shell.policy)
	service.appVersion = mygo.App.Version()
	service.openPath = func(path string) error {
		return mygo.Shell.OpenPath(path)
	}
	service.openExternal = func(u string) error {
		return mygo.Shell.OpenExternal(u)
	}
	service.relaunchApp = func() {
		mygo.App.Relaunch()
	}
	service.pickDirectory = func() (string, error) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:      shell.window,
			Title:       "选择任务包目录",
			ButtonLabel: "导入目录",
			Directory:   true,
		})
		if err != nil || len(paths) == 0 {
			return "", err
		}
		return paths[0], nil
	}
	service.pickFile = func() (string, error) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:      shell.window,
			Title:       "选择可执行文件或脚本",
			ButtonLabel: "选择",
			Directory:   false,
		})
		if err != nil || len(paths) == 0 {
			return "", err
		}
		return paths[0], nil
	}
	service.setLoginItem = func(enabled bool) error {
		return mygo.App.SetOpenAtLogin(enabled)
	}
	service.notifyDesktop = func(title, body string) {
		if !mygo.NotificationsSupported() {
			return
		}
		n := mygo.NewNotification(mygo.NotificationOptions{
			Title: title,
			Body:  body,
			Group: "taskpod",
		})
		_ = n.Show()
	}

	mygo.App.OnSecondInstance(func([]string, string) {
		shell.showWindow()
	})
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		shell.quitting = true
	})
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		if shell.tray != nil {
			shell.tray.Destroy()
			shell.tray = nil
		}
		service.Shutdown()
	})

	mygo.App.WhenReady(func() {
		startHidden := mygo.App.WasOpenedAtLogin()
		shell.window = mygo.NewWindow(mygo.WindowOptions{
			Title:           "TaskPod",
			Width:           1060,
			Height:          750,
			MinWidth:        780,
			MinHeight:       540,
			BackgroundColor: "light-dark(#f4f4f6, #1a1a1e)",
			TitleBarStyle:   mygo.TitleBarHiddenInset,
			StateKey:        "main",
			URL:             "/",
			Hidden:          startHidden,
		})
		shell.window.OnClose(func(event *mygo.CloseEvent) {
			if !shell.quitting && service.GetSettings().ShowInMenuBar {
				event.PreventDefault()
				shell.window.Hide()
			}
		})

		service.onStateChange = func() {
			mygo.RunOnMain(shell.syncTray)
		}
		shell.syncTray()
		if !startHidden {
			shell.showWindow()
		}
		service.startScheduler()
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
