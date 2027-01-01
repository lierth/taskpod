package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	maxCaptureBytes = 256 * 1024
	maxExcerptRunes = 800
	lookPathTTL     = 10 * time.Second
)

type lookPathEntry struct {
	found string
	until time.Time
}

type shebangCacheEntry struct {
	modUnixNano int64
	size        int64
	tokens      []string
}

var (
	pathCacheMu sync.RWMutex
	pathCache   = make(map[string]string)

	lookPathCacheMu sync.RWMutex
	lookPathCache   = make(map[string]lookPathEntry)

	shebangCacheMu sync.RWMutex
	shebangCache   = make(map[string]shebangCacheEntry)

	logDirCache sync.Map

	userHomeOnce sync.Once
	userHomeDir  string
)

func cachedUserHomeDir() string {
	userHomeOnce.Do(func() {
		userHomeDir, _ = os.UserHomeDir()
	})
	return userHomeDir
}

type scriptInput struct {
	TaskID        string          `json:"task_id"`
	EventID       string          `json:"event_id"`
	RunID         string          `json:"run_id"`
	Now           string          `json:"now"`
	PreviousState json.RawMessage `json:"previous_state"`
	Config        json.RawMessage `json:"config"`
}

type scriptResult struct {
	Status      string          `json:"status"`
	Summary     string          `json:"summary"`
	State       json.RawMessage `json:"state"`
	Data        json.RawMessage `json:"data"`
	Fingerprint string          `json:"fingerprint"`
}

type parsedOutcome struct {
	Status      string // "success" | "matched" | "not_matched"
	Summary     string
	State       json.RawMessage
	Data        json.RawMessage
	Fingerprint string
	OutputHash  string
	IsProtocol  bool
}

type taskExecution struct {
	Outcome       parsedOutcome
	ExitCode      int
	Stdout        string
	Stderr        string
	StdoutExcerpt string
	StderrExcerpt string
	LogPath       string
	Err           error
	DurationMs    int64
}

// boundedBuffer captures up to limit bytes and notes truncation.
type boundedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len() < b.limit {
		remain := b.limit - b.buf.Len()
		if len(p) <= remain {
			b.buf.Write(p)
		} else {
			b.buf.Write(p[:remain])
			b.truncated = true
		}
	} else {
		b.truncated = true
	}
	return len(p), nil
}

func (b *boundedBuffer) String() string {
	if b.truncated {
		return b.buf.String() + "\n...[truncated]"
	}
	return b.buf.String()
}

func buildAugmentedPATH(baseEnv []string, extraPath string) string {
	var current string
	for _, entry := range baseEnv {
		if strings.HasPrefix(entry, "PATH=") {
			current = strings.TrimPrefix(entry, "PATH=")
			break
		}
	}

	cacheKey := current + "\x00" + extraPath
	pathCacheMu.RLock()
	if cached, ok := pathCache[cacheKey]; ok {
		pathCacheMu.RUnlock()
		return cached
	}
	pathCacheMu.RUnlock()

	home := cachedUserHomeDir()
	defaults := []string{
		"/opt/homebrew/bin",
		"/opt/homebrew/sbin",
		"/usr/local/bin",
		"/usr/local/sbin",
		"/usr/bin",
		"/bin",
		"/usr/sbin",
		"/sbin",
	}
	if home != "" {
		defaults = append([]string{
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".cargo", "bin"),
		}, defaults...)
	}

	parts := make([]string, 0, 16)
	seen := make(map[string]bool, 16)
	addList := func(raw string) {
		for _, item := range strings.Split(raw, ":") {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			if strings.HasPrefix(item, "~/") && home != "" {
				item = filepath.Join(home, item[2:])
			}
			if !seen[item] {
				seen[item] = true
				parts = append(parts, item)
			}
		}
	}

	addList(extraPath)
	addList(current)
	for _, d := range defaults {
		addList(d)
	}
	result := strings.Join(parts, ":")

	pathCacheMu.Lock()
	if len(pathCache) >= 32 {
		pathCache = make(map[string]string)
	}
	pathCache[cacheKey] = result
	pathCacheMu.Unlock()
	return result
}

func lookPathIn(name, pathEnv string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	cacheKey := name + "\x00" + pathEnv
	now := time.Now()
	lookPathCacheMu.RLock()
	if entry, ok := lookPathCache[cacheKey]; ok && now.Before(entry.until) {
		lookPathCacheMu.RUnlock()
		return entry.found
	}
	lookPathCacheMu.RUnlock()

	found := ""
	if strings.Contains(name, string(os.PathSeparator)) {
		if fi, err := os.Stat(name); err == nil && !fi.IsDir() {
			found = name
		}
	} else {
		for _, dir := range strings.Split(pathEnv, ":") {
			if dir == "" {
				continue
			}
			candidate := filepath.Join(dir, name)
			if fi, err := os.Stat(candidate); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
				found = candidate
				break
			}
		}
	}

	lookPathCacheMu.Lock()
	if len(lookPathCache) >= 128 {
		lookPathCache = make(map[string]lookPathEntry)
	}
	lookPathCache[cacheKey] = lookPathEntry{found: found, until: now.Add(lookPathTTL)}
	lookPathCacheMu.Unlock()
	return found
}

func detectRuntimes(settings AppSettings) RuntimeInfo {
	pathEnv := buildAugmentedPATH(os.Environ(), settings.ExtraPath)
	shellPath := strings.TrimSpace(settings.DefaultShell)
	if shellPath == "" || lookPathIn(shellPath, pathEnv) == "" {
		if p := lookPathIn("/bin/zsh", pathEnv); p != "" {
			shellPath = p
		} else if p := lookPathIn("/bin/bash", pathEnv); p != "" {
			shellPath = p
		} else {
			shellPath = "/bin/sh"
		}
	}

	pyPath := strings.TrimSpace(settings.DefaultPython)
	if pyPath == "" {
		if p := lookPathIn("python3", pathEnv); p != "" {
			pyPath = p
		} else if p := lookPathIn("python", pathEnv); p != "" {
			pyPath = p
		}
	}

	uvPath := lookPathIn("uv", pathEnv)
	return RuntimeInfo{
		Shell:  shellPath,
		Python: pyPath,
		UV:     uvPath,
	}
}

// splitCommandTokens splits a command/interpreter string honoring single and double quotes.
func splitCommandTokens(input string) ([]string, error) {
	var tokens []string
	var cur strings.Builder
	inToken := false
	quote := rune(0)
	escaped := false

	for _, r := range input {
		if escaped {
			cur.WriteRune(r)
			inToken = true
			escaped = false
			continue
		}
		if r == '\\' && quote != '\'' {
			escaped = true
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
				inToken = true
			}
			continue
		}
		switch r {
		case '\'', '"':
			quote = r
			inToken = true
		case ' ', '\t', '\n', '\r':
			if inToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteRune(r)
			inToken = true
		}
	}
	if escaped {
		cur.WriteRune('\\')
		inToken = true
	}
	if quote != 0 {
		return nil, errors.New("参数中存在未闭合的引号")
	}
	if inToken {
		tokens = append(tokens, cur.String())
	}
	return tokens, nil
}

func readShebangTokens(scriptPath string) []string {
	fi, err := os.Stat(scriptPath)
	if err != nil || fi.IsDir() {
		return nil
	}
	modNano := fi.ModTime().UnixNano()
	size := fi.Size()

	shebangCacheMu.RLock()
	if cached, ok := shebangCache[scriptPath]; ok && cached.modUnixNano == modNano && cached.size == size {
		shebangCacheMu.RUnlock()
		return cached.tokens
	}
	shebangCacheMu.RUnlock()

	f, err := os.Open(scriptPath)
	if err != nil {
		return nil
	}
	var buf [256]byte
	n, _ := f.Read(buf[:])
	_ = f.Close()

	var tokens []string
	if n >= 2 && buf[0] == '#' && buf[1] == '!' {
		line := string(buf[2:n])
		if idx := strings.IndexByte(line, '\n'); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line != "" {
			fields := strings.Fields(line)
			if len(fields) > 0 {
				// Resolve `/usr/bin/env <prog>` directly so augmented PATH works cleanly.
				if filepath.Base(fields[0]) == "env" && len(fields) >= 2 {
					start := 1
					for start < len(fields) && strings.HasPrefix(fields[start], "-") {
						start++
					}
					if start < len(fields) {
						tokens = fields[start:]
					}
				} else {
					tokens = fields
				}
			}
		}
	}

	shebangCacheMu.Lock()
	if len(shebangCache) >= 256 {
		shebangCache = make(map[string]shebangCacheEntry)
	}
	shebangCache[scriptPath] = shebangCacheEntry{modUnixNano: modNano, size: size, tokens: tokens}
	shebangCacheMu.Unlock()
	return tokens
}

func resolveTaskCommand(task Task, settings AppSettings, pathEnv string) (string, []string, error) {
	rt := normalizeRuntime(task.Runtime)
	extraArgs := cleanArgs(task.Args)

	switch rt {
	case RuntimeBinary:
		exe := task.ScriptPath
		if strings.TrimSpace(exe) == "" {
			return "", nil, errors.New("未配置可执行文件路径")
		}
		if !strings.Contains(exe, string(os.PathSeparator)) {
			if found := lookPathIn(exe, pathEnv); found != "" {
				exe = found
			}
		}
		return exe, extraArgs, nil

	case RuntimePython:
		var cmdParts []string
		if interp := strings.TrimSpace(task.Interpreter); interp != "" {
			tokens, err := splitCommandTokens(interp)
			if err != nil {
				return "", nil, err
			}
			cmdParts = tokens
		}
		if len(cmdParts) == 0 && task.PackageDir != "" {
			for _, rel := range []string{".venv/bin/python", ".venv/bin/python3", "venv/bin/python", "venv/bin/python3"} {
				cand := filepath.Join(task.PackageDir, rel)
				if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
					cmdParts = []string{cand}
					break
				}
			}
		}
		if len(cmdParts) == 0 && strings.TrimSpace(settings.DefaultPython) != "" {
			tokens, err := splitCommandTokens(settings.DefaultPython)
			if err == nil && len(tokens) > 0 {
				cmdParts = tokens
			}
		}
		if len(cmdParts) == 0 {
			if found := lookPathIn("python3", pathEnv); found != "" {
				cmdParts = []string{found}
			} else if found := lookPathIn("python", pathEnv); found != "" {
				cmdParts = []string{found}
			} else {
				return "", nil, errors.New("未找到 Python 解释器，请在设置中配置默认 Python 路径")
			}
		}
		exe := cmdParts[0]
		if resolved := lookPathIn(exe, pathEnv); resolved != "" {
			exe = resolved
		}
		args := append([]string{}, cmdParts[1:]...)
		args = append(args, task.ScriptPath)
		args = append(args, extraArgs...)
		return exe, args, nil

	default: // RuntimeShell
		var cmdParts []string
		if interp := strings.TrimSpace(task.Interpreter); interp != "" {
			tokens, err := splitCommandTokens(interp)
			if err != nil {
				return "", nil, err
			}
			cmdParts = tokens
		}
		if len(cmdParts) == 0 {
			if sb := readShebangTokens(task.ScriptPath); len(sb) > 0 {
				cmdParts = sb
			}
		}
		if len(cmdParts) == 0 {
			shell := strings.TrimSpace(settings.DefaultShell)
			if shell == "" {
				shell = "/bin/zsh"
			}
			if lookPathIn(shell, pathEnv) == "" {
				shell = "/bin/sh"
			}
			cmdParts = []string{shell}
		}
		exe := cmdParts[0]
		if resolved := lookPathIn(exe, pathEnv); resolved != "" {
			exe = resolved
		}
		args := append([]string{}, cmdParts[1:]...)
		args = append(args, task.ScriptPath)
		args = append(args, extraArgs...)
		return exe, args, nil
	}
}

func runTaskScript(
	task Task,
	runID string,
	now time.Time,
	settings AppSettings,
	logsDir string,
) taskExecution {
	started := time.Now()
	timeoutSec := task.TimeoutSecond
	if timeoutSec <= 0 {
		timeoutSec = settings.DefaultTimeoutSec
	}
	if timeoutSec <= 0 {
		timeoutSec = 60
	}
	timeout := time.Duration(timeoutSec) * time.Second

	baseEnv := os.Environ()
	pathEnv := buildAugmentedPATH(baseEnv, settings.ExtraPath)
	exe, args, resolveErr := resolveTaskCommand(task, settings, pathEnv)
	if resolveErr != nil {
		return taskExecution{
			ExitCode:   -1,
			DurationMs: time.Since(started).Milliseconds(),
			Err:        resolveErr,
		}
	}

	prevState := json.RawMessage(compactJSON(json.RawMessage(task.LastStateJSON)))
	cfgJSON := json.RawMessage(compactJSON(json.RawMessage(task.ConfigJSON)))
	input := scriptInput{
		TaskID:        task.ID,
		EventID:       task.ID,
		RunID:         runID,
		Now:           now.UTC().Format(time.RFC3339),
		PreviousState: prevState,
		Config:        cfgJSON,
	}
	body, _ := json.Marshal(input)

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.Command(exe, args...)
	configureProcessGroup(cmd)
	cmd.Stdin = bytes.NewReader(body)

	workDir := strings.TrimSpace(task.WorkingDir)
	if workDir == "" {
		if task.PackageDir != "" {
			workDir = task.PackageDir
		} else if task.ScriptPath != "" {
			workDir = filepath.Dir(task.ScriptPath)
		}
	}
	if workDir != "" {
		cmd.Dir = workDir
	}
	cmd.Env = buildTaskEnv(baseEnv, pathEnv, task, runID, settings)

	stdoutBuf := &boundedBuffer{limit: maxCaptureBytes}
	stderrBuf := &boundedBuffer{limit: maxCaptureBytes}
	cmd.Stdout = stdoutBuf
	cmd.Stderr = stderrBuf

	redactor := newSecretRedactor(settings, task.Env)
	execOut := taskExecution{}
	if err := cmd.Start(); err != nil {
		execOut.ExitCode = -1
		execOut.DurationMs = time.Since(started).Milliseconds()
		execOut.Err = fmt.Errorf("无法启动任务: %s", applyRedactor(redactor, err.Error()))
		return execOut
	}

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	var waitErr error
	timedOut := false
	select {
	case waitErr = <-waitCh:
	case <-ctx.Done():
		timedOut = true
		killProcessGroup(cmd)
		waitErr = <-waitCh
	}

	execOut.DurationMs = time.Since(started).Milliseconds()
	rawStdout := stdoutBuf.String()
	rawStderr := stderrBuf.String()
	execOut.Stdout = applyRedactor(redactor, rawStdout)
	execOut.Stderr = applyRedactor(redactor, rawStderr)
	execOut.StdoutExcerpt = excerpt(execOut.Stdout, maxExcerptRunes)
	execOut.StderrExcerpt = excerpt(execOut.Stderr, maxExcerptRunes)

	if logsDir != "" {
		execOut.LogPath = writeRunLog(logsDir, task.ID, runID, execOut.Stdout, execOut.Stderr)
	}

	if timedOut {
		execOut.ExitCode = -1
		execOut.Err = fmt.Errorf("任务执行超时（超过 %d 秒）", timeoutSec)
		return execOut
	}
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			execOut.ExitCode = exitErr.ExitCode()
		} else {
			execOut.ExitCode = -1
		}
		errMsg := fmt.Sprintf("退出码 %d", execOut.ExitCode)
		if s := strings.TrimSpace(execOut.StderrExcerpt); s != "" {
			errMsg += ": " + firstLine(s)
		} else if s := strings.TrimSpace(execOut.StdoutExcerpt); s != "" {
			errMsg += ": " + lastNonEmptyLine(s)
		}
		execOut.Err = errors.New(applyRedactor(redactor, errMsg))
		return execOut
	}

	outcome, parseErr := parseTaskOutputWithRedactor(normalizeOutputMode(task.OutputMode), rawStdout, execOut.Stdout, redactor)
	if parseErr != nil {
		execOut.Err = parseErr
		return execOut
	}
	execOut.Outcome = outcome
	return execOut
}

func parseTaskOutput(mode, rawStdout string, settings AppSettings, taskEnv []EnvVar) (parsedOutcome, error) {
	redactor := newSecretRedactor(settings, taskEnv)
	return parseTaskOutputWithRedactor(mode, rawStdout, applyRedactor(redactor, rawStdout), redactor)
}

func parseTaskOutputWithRedactor(mode, rawStdout, redactedStdout string, redactor *strings.Replacer) (parsedOutcome, error) {
	trimmed := strings.TrimSpace(rawStdout)
	redactedTrimmed := strings.TrimSpace(redactedStdout)

	hash := ""
	if trimmed != "" {
		sum := sha256.Sum256([]byte(trimmed))
		hash = hex.EncodeToString(sum[:])
	}

	tryProtocol := func() (parsedOutcome, bool, error) {
		if !strings.HasPrefix(trimmed, "{") || !strings.HasSuffix(trimmed, "}") {
			return parsedOutcome{}, false, nil
		}
		var result scriptResult
		if err := json.Unmarshal([]byte(trimmed), &result); err != nil {
			return parsedOutcome{}, false, err
		}
		status := strings.TrimSpace(result.Status)
		if status != "matched" && status != "not_matched" {
			return parsedOutcome{}, false, fmt.Errorf("协议 status 必须是 matched 或 not_matched（收到 %q）", status)
		}
		return parsedOutcome{
			Status:      status,
			Summary:     applyRedactor(redactor, strings.TrimSpace(result.Summary)),
			State:       json.RawMessage(compactJSON(result.State)),
			Data:        json.RawMessage(compactJSON(result.Data)),
			Fingerprint: strings.TrimSpace(result.Fingerprint),
			OutputHash:  hash,
			IsProtocol:  true,
		}, true, nil
	}

	switch mode {
	case OutputModeProtocol:
		out, ok, err := tryProtocol()
		if !ok {
			if err != nil {
				return parsedOutcome{}, fmt.Errorf("任务输出不符合 JSON 协议: %s", err.Error())
			}
			return parsedOutcome{}, errors.New("任务输出不是有效 JSON 协议对象")
		}
		return out, nil

	case OutputModeAuto:
		if out, ok, _ := tryProtocol(); ok {
			return out, nil
		}
		fallthrough

	default: // OutputModePlain
		summary := lastNonEmptyLine(redactedTrimmed)
		if summary == "" {
			summary = "执行成功"
		}
		summary = excerpt(summary, 200)
		return parsedOutcome{
			Status:      "success",
			Summary:     summary,
			State:       json.RawMessage("{}"),
			Data:        json.RawMessage("{}"),
			Fingerprint: hash,
			OutputHash:  hash,
			IsProtocol:  false,
		}, nil
	}
}

func isPathEnv(entry string) bool {
	k, _, ok := strings.Cut(entry, "=")
	return ok && strings.EqualFold(k, "PATH")
}

func buildTaskEnv(base []string, pathEnv string, task Task, runID string, settings AppSettings) []string {
	env := make([]string, 0, len(base)+len(task.Env)+14)
	for _, entry := range base {
		if isPathEnv(entry) || isProxyEnv(entry) {
			continue
		}
		env = append(env, entry)
	}
	env = append(env,
		"PATH="+pathEnv,
		"PYTHONUNBUFFERED=1",
		"TASKPOD_TASK_ID="+task.ID,
		"TASKPOD_TASK_NAME="+task.Name,
		"TASKPOD_RUN_ID="+runID,
		// Legacy aliases kept for Event Monitor scripts.
		"EVENT_MONITOR_EVENT_ID="+task.ID,
		"EVENT_MONITOR_RUN_ID="+runID,
	)
	if task.PackageDir != "" {
		env = append(env, "TASKPOD_TASK_DIR="+task.PackageDir)
	}
	env = appendProxyEnv(env, settings)
	for _, kv := range cleanEnvVars(task.Env) {
		env = append(env, kv.Key+"="+kv.Value)
	}
	return env
}

func writeRunLog(logsDir, taskID, runID, stdout, stderr string) string {
	dir := filepath.Join(logsDir, taskID)
	if _, ok := logDirCache.Load(dir); !ok {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return ""
		}
		logDirCache.Store(dir, struct{}{})
	}
	path := filepath.Join(dir, runID+".log")
	var buf bytes.Buffer
	buf.Grow(len(stdout) + len(stderr) + 40)
	buf.WriteString("=== STDOUT ===\n")
	buf.WriteString(stdout)
	if !strings.HasSuffix(stdout, "\n") {
		buf.WriteByte('\n')
	}
	buf.WriteString("\n=== STDERR ===\n")
	buf.WriteString(stderr)
	if !strings.HasSuffix(stderr, "\n") {
		buf.WriteByte('\n')
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		if os.IsNotExist(err) {
			if mkErr := os.MkdirAll(dir, 0o700); mkErr == nil {
				logDirCache.Store(dir, struct{}{})
				if os.WriteFile(path, buf.Bytes(), 0o600) == nil {
					return path
				}
			}
		}
		return ""
	}
	return path
}

func newSecretRedactor(settings AppSettings, taskEnv []EnvVar) *strings.Replacer {
	var pairs []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if len(s) >= 4 {
			pairs = append(pairs, s, "***")
		}
	}
	add(settings.TelegramBotToken)
	add(settings.BarkKey)
	add(settings.ProxyPassword)
	add(settings.WebhookSecret)
	add(settings.EmailPassword)
	for _, kv := range taskEnv {
		if kv.Secret && kv.Value != "" {
			add(kv.Value)
		}
	}
	if len(pairs) == 0 {
		return nil
	}
	return strings.NewReplacer(pairs...)
}

func applyRedactor(r *strings.Replacer, text string) string {
	if r == nil || text == "" {
		return text
	}
	return r.Replace(text)
}

func redactSecrets(settings AppSettings, taskEnv []EnvVar, text string) string {
	if text == "" {
		return ""
	}
	return applyRedactor(newSecretRedactor(settings, taskEnv), text)
}

func compactJSON(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "{}"
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, trimmed); err != nil {
		return "{}"
	}
	return buf.String()
}

func excerpt(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "…"
}

func firstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return excerpt(line, 180)
		}
	}
	return ""
}

func lastNonEmptyLine(s string) string {
	lines := strings.Split(s, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line != "" {
			return excerpt(line, 180)
		}
	}
	return ""
}
