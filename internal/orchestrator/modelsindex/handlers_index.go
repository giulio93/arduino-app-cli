// This file is part of arduino-app-cli.
//
// SPDX-FileCopyrightText: Arduino s.r.l. and/or its affiliated companies
// SPDX-License-Identifier: GPL-3.0-or-later

package modelsindex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"

	composetmpl "github.com/compose-spec/compose-go/v2/template"
	"github.com/goccy/go-yaml"
	"github.com/moby/moby/client"
	"go.bug.st/f"

	"github.com/arduino/go-paths-helper"

	"github.com/arduino/arduino-app-cli/internal/dockerhelper"
	"github.com/arduino/arduino-app-cli/internal/orchestrator/config"
	"github.com/arduino/arduino-app-cli/internal/platform"
)

type HandlerActions struct {
	Download []string
	Delete   []string
	Check    []string
	Info     []string
}

func (a HandlerActions) validate(id string) error {
	if len(a.Download) == 0 {
		return fmt.Errorf("handler %q: missing required action \"download\"", id)
	}
	if len(a.Delete) == 0 {
		return fmt.Errorf("handler %q: missing required action \"delete\"", id)
	}
	if len(a.Check) == 0 {
		return fmt.Errorf("handler %q: missing required action \"check\"", id)
	}
	return nil
}

type ModelHandler struct {
	ID      string
	Image   string
	Volumes []string
	Actions HandlerActions
}

const handlersFileName = "models-handlers.yaml"

func loadHandlers(dir *paths.Path, modelsDir *paths.Path, cfg config.Configuration, plat platform.Platform) (*HandlersIndex, error) {
	// TODO : we should add a method on config to return env variables
	configEnv := map[string]string{
		"DOCKER_REGISTRY_BASE": cfg.DockerRegistryBase(),
		"BOARD_NAME":           plat.BoardName,
		"MODELS_PATH":          modelsDir.String(),
	}

	handlersFile := dir.Join(handlersFileName)
	if handlersFile.NotExist() {
		return nil, nil
	}

	content, err := handlersFile.ReadFile()
	if err != nil {
		return nil, err
	}

	var raw rawHandlersList
	if err := yaml.Unmarshal(content, &raw); err != nil {
		return nil, fmt.Errorf("models-handlers.yaml: %w", err)
	}

	handlers := make(map[string]ModelHandler, len(raw.Handlers))
	for _, handlerMap := range raw.Handlers {
		for id, entry := range handlerMap {
			if id == "" {
				return nil, fmt.Errorf("models-handlers.yaml: handler has empty id")
			}
			if entry.Image == "" {
				return nil, fmt.Errorf("models-handlers.yaml: handler %q missing required field \"image\"", id)
			}
			var actions HandlerActions
			for _, actionMap := range entry.Actions {
				for name, actionEntry := range actionMap {
					switch name {
					case "download":
						actions.Download = actionEntry.Command
					case "delete":
						actions.Delete = actionEntry.Command
					case "check":
						actions.Check = actionEntry.Command
					case "info":
						actions.Info = actionEntry.Command
					}
				}
			}
			if err := actions.validate(id); err != nil {
				return nil, fmt.Errorf("models-handlers.yaml: %w", err)
			}
			if len(entry.Volumes) == 0 {
				return nil, fmt.Errorf("models-handlers.yaml: handler %q missing required field \"volumes\"", id)
			}
			handlers[id] = ModelHandler{
				ID:      id,
				Image:   entry.Image,
				Volumes: entry.Volumes,
				Actions: actions,
			}
		}
	}

	return &HandlersIndex{handlers: handlers, configEnv: configEnv}, nil
}

// WriteHandlers writes into dir a models-handlers.yaml holding only the handlers named,
// as the assets file states them. freeze answers their ${VAR} before the file lands.
func WriteHandlers(assetDir *paths.Path, dir *paths.Path, ids []string, freeze func([]byte) ([]byte, error)) error {
	content, err := assetDir.Join(handlersFileName).ReadFile()
	if err != nil {
		return err
	}

	var raw rawHandlersList
	if err := yaml.Unmarshal(content, &raw); err != nil {
		return fmt.Errorf("%s: %w", handlersFileName, err)
	}

	raw.Handlers = slices.DeleteFunc(raw.Handlers, func(entry map[string]rawHandlerEntry) bool {
		return !slices.ContainsFunc(ids, func(id string) bool { _, declares := entry[id]; return declares })
	})
	data, err := yaml.Marshal(raw)
	if err != nil {
		return err
	}
	if data, err = freeze(data); err != nil {
		return fmt.Errorf("%s: %w", handlersFileName, err)
	}
	return dir.Join(handlersFileName).WriteFile(data)
}

// resolveVars substitutes compose-style ${VAR} and ${VAR:-default} placeholders
// in raw using the provided vars map. Unknown variables are left unchanged.
func ResolveVars(raw string, vars map[string]string) string {
	result, err := composetmpl.Substitute(raw, func(key string) (string, bool) {
		v, ok := vars[key]
		return v, ok
	})
	if err != nil {
		slog.Warn("cannot resolve template variables", "raw", raw, "err", err)
		return raw
	}
	return result
}

// ResolveVarsSlice applies ResolveVars to each string in raws and returns a new slice with the results.
func ResolveVarsSlice(raws []string, vars map[string]string) []string {
	return f.Map(raws, func(v string) string {
		return ResolveVars(v, vars)
	})
}

type HandlersIndex struct {
	handlers  map[string]ModelHandler
	configEnv map[string]string
}

func (h *HandlersIndex) GetHandlerByID(id string) (ModelHandler, bool) {
	handler, ok := h.handlers[id]
	return handler, ok
}

const (
	llmBrickID           = "arduino:llm"
	vlmBrickID           = "arduino:vlm"
	multimodalLLMBrickID = "arduino:multimodal_llm"
	decisionModelBrickID = "arduino:decision_model"
)

// bricksForMultimodal says which bricks can run a model nothing declares. An mmproj file is
// what makes a llama.cpp GGUF multimodal, so a download that fetched one goes to the bricks
// that read images, and one that did not to the text brick. The decision brick takes
// either: it serves a model with or without its mmproj.
func bricksForMultimodal(mmproj string) []BrickConfig {
	if mmproj != "" {
		return []BrickConfig{{ID: vlmBrickID}, {ID: multimodalLLMBrickID}, {ID: decisionModelBrickID}}
	}
	return []BrickConfig{{ID: llmBrickID}, {ID: decisionModelBrickID}}
}

// setSourceURL records the link a model was downloaded from. The declaration wins: a
// curated entry names its own source, and that reads the same before and after an install.
// Into a copy, because a listed model shares its metadata map with its index entry.
func (m *AIModel) setSourceURL(url string) {
	if _, declared := m.Metadata["source-model-url"]; url == "" || declared {
		return
	}
	metadata := make(map[string]string, len(m.Metadata)+1)
	maps.Copy(metadata, m.Metadata)
	metadata["source-model-url"] = url
	m.Metadata = metadata
}

func (m *AIModel) setMetadata(values map[string]string) {
	maps.DeleteFunc(values, func(_, v string) bool { return v == "" })
	if len(values) == 0 {
		return
	}
	metadata := make(map[string]string, len(m.Metadata)+len(values))
	maps.Copy(metadata, m.Metadata)
	maps.Copy(metadata, values)
	m.Metadata = metadata
}

type MessageType string

const (
	UnknownType  MessageType = ""
	ProgressType MessageType = "progress"
	InfoType     MessageType = "info"
	ErrorType    MessageType = "error"
	DoneType     MessageType = "done"
)

type StreamMessage struct {
	err      string
	errCode  string
	data     string
	progress *Progress
	done     string
	model    *DownloadedModel
}

type DownloadedModel struct {
	ID   string
	Size uint64
}

type Progress struct {
	Name     string
	Total    int64
	Current  int64
	Progress float32
}

func (p *StreamMessage) IsData() bool           { return p.data != "" }
func (p *StreamMessage) IsError() bool          { return p.err != "" }
func (p *StreamMessage) IsProgress() bool       { return p.progress != nil }
func (p *StreamMessage) IsDone() bool           { return p.done != "" }
func (p *StreamMessage) GetData() string        { return p.data }
func (p *StreamMessage) GetError() string       { return p.err }
func (p *StreamMessage) GetProgress() *Progress { return p.progress }
func (p *StreamMessage) GetDone() string        { return p.done }

func (p *StreamMessage) GetErrorCode() string { return p.errCode }

// GetModel is nil until the handler names what it wrote, and stays nil for a handler too
// old to report it.
func (p *StreamMessage) GetModel() *DownloadedModel { return p.model }
func (p *StreamMessage) GetType() MessageType {
	if p.IsData() {
		return InfoType
	}
	if p.IsProgress() {
		return ProgressType
	}
	if p.IsError() {
		return ErrorType
	}
	if p.IsDone() {
		return DoneType
	}
	return UnknownType
}

// The events a download handler reports. StreamMessage keeps its fields unexported, so a
// message always carries exactly one kind of payload.
func NewInfoMessage(description string, model *DownloadedModel) StreamMessage {
	return StreamMessage{data: description, model: model}
}

func NewProgressMessage(p Progress) StreamMessage {
	return StreamMessage{progress: &p}
}

func NewErrorMessage(code, description string) StreamMessage {
	return StreamMessage{err: description, errCode: code}
}

func NewDoneMessage(description string) StreamMessage {
	return StreamMessage{done: description}
}

func parseDownloadHandlerLine(line string, publish func(StreamMessage)) {
	var raw struct {
		Event       string  `json:"event"`
		Description string  `json:"description"`
		Current     int64   `json:"current"`
		Total       int64   `json:"total"`
		SizeMB      float64 `json:"size_mb"`
		Unit        string  `json:"unit"`
		ModelID     string  `json:"model_id"`
		Code        string  `json:"code"`
	}
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		slog.Debug("non-JSON stdout from handler", "line", line)
		return
	}

	switch raw.Event {
	case "start":
		publish(NewInfoMessage(raw.Description, nil))
	case "update":
		publish(NewProgressMessage(Progress{
			Name:     raw.Description,
			Current:  raw.Current,
			Total:    raw.Total,
			Progress: float32(raw.Current) / float32(raw.Total) * 100,
		}))
	case "complete":
		publish(NewDoneMessage("download complete"))
	case "info":
		// The model the handler made of the files it wrote. The event lists the files too,
		// but the id is reported outright now, so nothing parses them.
		var model *DownloadedModel
		if raw.ModelID != "" {
			// Reported only once the handler has recorded the model, so an id here means
			// a later listing can resolve it too.
			model = &DownloadedModel{ID: raw.ModelID, Size: uint64(raw.SizeMB * 1024 * 1024)}
		}
		publish(NewInfoMessage(raw.Description, model))
	case "error":
		publish(NewErrorMessage(raw.Code, raw.Description))
	default:
		slog.Warn("unknown event from handler", "event", raw.Event, "line", line)
	}
}

// parseInfoSize returns the download size an info action reports in its stat event.
// false: no stat event, one with no size, or an error event.
func parseInfoSize(out []byte) (uint64, bool) {
	var size uint64
	var found bool
	for line := range bytes.Lines(out) {
		var raw struct {
			Event       string   `json:"event"`
			Description string   `json:"description"`
			SizeBytes   *uint64  `json:"size_bytes"`
			SizeMB      *float64 `json:"size_mb"`
		}
		if err := json.Unmarshal(line, &raw); err != nil {
			slog.Debug("non-JSON stdout from info action", "line", string(line))
			continue
		}
		switch raw.Event {
		case "error":
			slog.Warn("info action reported an error, size unknown", "description", raw.Description)
			return 0, false
		case "stat":
			switch {
			case raw.SizeBytes != nil && *raw.SizeBytes > 0:
				size, found = *raw.SizeBytes, true
			case raw.SizeMB != nil && *raw.SizeMB > 0:
				size, found = uint64(*raw.SizeMB*1024*1024), true
			}
		}
	}
	return size, found
}

func (h *HandlersIndex) GetDockerImages() []string {
	if h == nil {
		slog.Warn("handlers index is nil, cannot get model handler images")
		return []string{}
	}

	images := make(map[string]struct{})
	for _, handler := range h.handlers {
		image := ResolveVars(handler.Image, h.configEnv)
		images[image] = struct{}{}
	}

	return slices.Collect(maps.Keys(images))
}

type rawActionEntry struct {
	Command []string `yaml:"command"`
}

type rawHandlerEntry struct {
	Description string                      `yaml:"description"`
	Image       string                      `yaml:"image"`
	Volumes     []string                    `yaml:"volumes"`
	Actions     []map[string]rawActionEntry `yaml:"actions"`
}

type rawHandlersList struct {
	Handlers []map[string]rawHandlerEntry `yaml:"handlers"`
}

func deleteInternalModel(ctx context.Context, cli client.APIClient, model AIModel, handler ModelHandler, plat platform.Platform, configEnv map[string]string) error {
	if model.Deployment == nil || model.Deployment.Handler == "" {
		return fmt.Errorf("model %q has no deployment handler", model.ID)
	}

	envVars := model.Deployment.VariablesForPlatform(plat.BoardName)
	maps.Insert(envVars, maps.All(configEnv)) // include config env vars for template resolution

	slog.Debug("running delete action", "model", model.ID)
	return dockerhelper.Run(ctx, cli, dockerhelper.RunOptions{
		Image:  ResolveVars(handler.Image, envVars),
		Cmd:    handler.Actions.Delete,
		Binds:  ResolveVarsSlice(handler.Volumes, envVars),
		Env:    envVars,
		Stdout: io.Discard,
		Stderr: f.NewCallbackWriter(func(line string) {
			slog.Debug("handler stderr", "line", line)
		}),
	})
}

func getModelSize(ctx context.Context, cli client.APIClient, handler ModelHandler, envVars map[string]string) (uint64, bool, error) {
	if len(handler.Actions.Info) == 0 {
		return 0, false, nil
	}

	var buf, stderr bytes.Buffer
	err := dockerhelper.Run(ctx, cli, dockerhelper.RunOptions{
		Image:  ResolveVars(handler.Image, envVars),
		Cmd:    handler.Actions.Info,
		Binds:  ResolveVarsSlice(handler.Volumes, envVars),
		Env:    envVars,
		Stdout: &buf,
		Stderr: &stderr,
	})
	if err != nil {
		return 0, false, fmt.Errorf("running info action: %w: %s", err, stderr.String())
	}

	outputSize, found := parseInfoSize(buf.Bytes())
	return outputSize, found, nil
}

func isModelInstalled(ctx context.Context, cli client.APIClient, handler ModelHandler, envVars map[string]string) bool {
	if len(handler.Actions.Check) == 0 {
		return false
	}

	var buf, stderr bytes.Buffer
	err := dockerhelper.Run(ctx, cli, dockerhelper.RunOptions{
		Image:  ResolveVars(handler.Image, envVars),
		Cmd:    handler.Actions.Check,
		Binds:  ResolveVarsSlice(handler.Volumes, envVars),
		Env:    envVars,
		Stdout: &buf,
		Stderr: &stderr,
	})
	if err != nil && !hasErrorEvent(buf.Bytes()) {
		slog.Warn("check action failed, model assumed not on disk", "err", err, "stderr", stderr.String())
	}

	return parseCheckInstalled(buf.Bytes())
}

func hasErrorEvent(out []byte) bool {
	for line := range bytes.Lines(out) {
		var raw struct {
			Event string `json:"event"`
		}
		if json.Unmarshal(line, &raw) == nil && MessageType(raw.Event) == ErrorType {
			return true
		}
	}
	return false
}

func parseCheckInstalled(out []byte) bool {
	for line := range bytes.Lines(out) {
		var raw struct {
			Event       string `json:"event"`
			Downloading *bool  `json:"downloading"`
		}
		if err := json.Unmarshal(line, &raw); err != nil {
			continue
		}
		if MessageType(raw.Event) == InfoType && raw.Downloading != nil && !*raw.Downloading {
			return true
		}
	}
	return false
}
