// This file is part of arduino-app-cli.
//
// SPDX-FileCopyrightText: Arduino s.r.l. and/or its affiliated companies
// SPDX-License-Identifier: GPL-3.0-or-later

package modelsindex

// The files the models-downloader handlers write, read as list_models.py in
// app-bricks-py reads them (see docs/adr/0001-go-model-listing.md).

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
)

const (
	markerName       = ".download"
	recordName       = ".arduino_metadata.yaml"
	ggufSuffix       = ".gguf"
	multimodalSuffix = "-multimodal"
	recordOriginUser = "user"
	mib              = 1024 * 1024
)

// downloadMarker is the ".download" file of a transfer in flight or interrupted.
type downloadMarker struct {
	modelURL       string
	modelDirectory string
	filePatterns   []string
	// blank is a "{}" marker: list_models.py tests a curated model's marker for truth, and an empty object is false.
	blank bool
}

// readMarker returns nil only when the file cannot be read: an unparsable one is the legacy plaintext marker.
func readMarker(p string) *downloadMarker {
	data, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	text := strings.TrimSpace(string(data))
	if text == "" {
		return &downloadMarker{}
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(text), &raw); err != nil || raw == nil {
		return &downloadMarker{modelDirectory: text}
	}
	m := &downloadMarker{modelURL: anyString(raw["model_url"]), modelDirectory: anyString(raw["model_directory"]), blank: len(raw) == 0}
	if patterns, ok := raw["file_patterns"].([]any); ok {
		for _, p := range patterns {
			if s, ok := p.(string); ok {
				m.filePatterns = append(m.filePatterns, s)
			} else {
				m.filePatterns = append(m.filePatterns, "")
			}
		}
	}
	return m
}

func (m *downloadMarker) covers(filename string) bool {
	if len(m.filePatterns) == 0 {
		return true
	}
	for _, p := range m.filePatterns {
		if p == "" {
			continue
		}
		// fnmatch negates a class with "!", path.Match with "^".
		if ok, _ := path.Match(strings.ReplaceAll(p, "[!", "[^"), filename); ok {
			return true
		}
	}
	return false
}

func (m *downloadMarker) multimodal() bool {
	for _, p := range m.filePatterns {
		if strings.Contains(p, "mmproj") {
			return true
		}
	}
	return false
}

// llamacppName names a pending llamacpp download from its marker.
func (m *downloadMarker) llamacppName(root string) string {
	if m.modelURL != "" {
		base := lastSegment(m.modelURL)
		if strings.HasSuffix(base, ggufSuffix) {
			return splitExt(base)
		}
		if base != "" {
			return base
		}
	}
	if m.modelDirectory != "" {
		return path.Base(strings.TrimRight(m.modelDirectory, "/"))
	}
	return filepath.Base(root)
}

// downloadRecord is one entry of a ".arduino_metadata.yaml" file.
type downloadRecord struct {
	modelID string
	origin  string
	handler string
	files   []string
	inputs  map[string]string
}

type recordKinds struct{ text, multimodal bool }

func (k recordKinds) any() bool { return k.text || k.multimodal }

func (k recordKinds) has(multimodal bool) bool {
	if multimodal {
		return k.multimodal
	}
	return k.text
}

// recordReader parses each record file once per listing.
type recordReader map[string][]downloadRecord

// read returns the records of dir, or nil when its file is missing or unusable.
func (r recordReader) read(dir string) []downloadRecord {
	if records, ok := r[dir]; ok {
		return records
	}
	records := parseRecords(filepath.Join(dir, recordName))
	r[dir] = records
	return records
}

func parseRecords(p string) []downloadRecord {
	data, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil
	}
	list, _ := doc["models"].([]any)
	records := make([]downloadRecord, 0, len(list))
	for _, item := range list {
		raw, ok := item.(map[string]any)
		if !ok {
			continue
		}
		rec := downloadRecord{
			modelID: anyString(raw["model_id"]),
			origin:  anyString(raw["model_origin"]),
			handler: anyString(raw["handler"]),
		}
		if files, ok := raw["files"].([]any); ok {
			for _, f := range files {
				if s, ok := f.(string); ok {
					rec.files = append(rec.files, s)
				}
			}
		}
		if inputs, ok := raw["inputs"].(map[string]any); ok {
			rec.inputs = make(map[string]string, len(inputs))
			for k, v := range inputs {
				rec.inputs[k] = anyString(v)
			}
		}
		records = append(records, rec)
	}
	return records
}

func isMmproj(rel string) bool { return strings.Contains(path.Base(rel), "mmproj") }

func (r downloadRecord) namesProjector() bool {
	for _, f := range r.files {
		if isMmproj(f) {
			return true
		}
	}
	return false
}

func (r downloadRecord) namesFile(rel string) bool {
	name := path.Base(rel)
	for _, f := range r.files {
		if f == rel || path.Base(f) == name {
			return true
		}
	}
	return false
}

// kinds: a record from before the text/multimodal split names the projector under the text id and counts for both.
func (r downloadRecord) kinds() recordKinds {
	if !r.namesProjector() {
		return recordKinds{text: true}
	}
	if strings.HasSuffix(r.modelID, multimodalSuffix) {
		return recordKinds{multimodal: true}
	}
	return recordKinds{text: true, multimodal: true}
}

// recordForFile picks the record naming rel; multimodal selects the one that names a projector, nil takes the first.
func recordForFile(records []downloadRecord, rel string, multimodal *bool) *downloadRecord {
	for i, rec := range records {
		if multimodal != nil && rec.namesProjector() != *multimodal {
			continue
		}
		if rec.namesFile(rel) {
			return &records[i]
		}
	}
	return nil
}

func recordForModelID(records []downloadRecord, id string) *downloadRecord {
	for i, rec := range records {
		if id != "" && rec.modelID == id {
			return &records[i]
		}
	}
	return nil
}

// fileRecord looks for the record of file from its own directory up to base.
func (r recordReader) fileRecord(file, base string, multimodal *bool) *downloadRecord {
	var found *downloadRecord
	walkUp(file, base, func(dir, rel string) bool {
		found = recordForFile(r.read(dir), rel, multimodal)
		return found != nil
	})
	return found
}

// fileKinds says which models of file its records installed, looked up like fileRecord.
func (r recordReader) fileKinds(file, base string) recordKinds {
	var kinds recordKinds
	walkUp(file, base, func(dir, rel string) bool {
		for _, rec := range r.read(dir) {
			if rec.namesFile(rel) {
				k := rec.kinds()
				kinds.text = kinds.text || k.text
				kinds.multimodal = kinds.multimodal || k.multimodal
			}
		}
		return kinds.any()
	})
	return kinds
}

func walkUp(file, base string, visit func(dir, rel string) bool) {
	dir := filepath.Dir(file)
	for {
		rel, err := filepath.Rel(dir, file)
		if err == nil && visit(dir, filepath.ToSlash(rel)) {
			return
		}
		parent := filepath.Dir(dir)
		if dir == base || parent == dir {
			return
		}
		dir = parent
	}
}

func isBookkeeping(name string) bool {
	return name == markerName || strings.HasPrefix(name, recordName)
}

// pathSizeBytes measures model content without following symlinks; false when p is missing.
func pathSizeBytes(p string) (int64, bool) {
	info, err := os.Lstat(p)
	if err != nil {
		return 0, false
	}
	if info.Mode().IsRegular() {
		return info.Size(), true
	}
	if !info.IsDir() {
		return 0, false
	}
	var total int64
	_ = filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() && !isBookkeeping(d.Name()) {
			if fi, err := d.Info(); err == nil {
				total += fi.Size()
			}
		}
		return nil
	})
	return total, true
}

func pathsSizeBytes(ps []string) (int64, bool) {
	if len(ps) == 0 {
		return 0, false
	}
	var total int64
	for _, p := range ps {
		size, ok := pathSizeBytes(p)
		if !ok {
			return 0, false
		}
		total += size
	}
	return total, true
}

// sizeMB keeps the container's two-decimal MiB rounding, so sizes read as they did before the port.
func sizeMB(b int64) float64 { return math.Round(float64(b)/mib*100) / 100 }

func mbToBytes(mb float64) uint64 { return uint64(mb * mib) }

// ggufDeclaration is where a curated llamacpp entry expects its GGUF; an empty filename covers any GGUF of directory.
type ggufDeclaration struct {
	directory  string
	filename   string
	modelID    string
	multimodal bool
}

func (d ggufDeclaration) covers(relDir, filename string, multimodal bool) bool {
	if d.multimodal != multimodal {
		return false
	}
	if relDir != d.directory && !strings.HasPrefix(relDir, d.directory+"/") {
		return false
	}
	return d.filename == "" || d.filename == filename
}

func anyDeclarationCovers(decls []ggufDeclaration, relDir, filename string, multimodal bool) bool {
	for _, d := range decls {
		if d.covers(relDir, filename, multimodal) {
			return true
		}
	}
	return false
}

// declaredGGUFs reads the declarations of every platform of every entry, whatever board it is for.
func declaredGGUFs(models []AIModel) []ggufDeclaration {
	var decls []ggufDeclaration
	for _, m := range models {
		if m.Deployment == nil {
			continue
		}
		for _, platform := range m.Deployment.Variables {
			for _, name := range sortedKeys(platform) {
				vars := platform[name].Variables
				if modelSubdir(vars["models_repository"]) != llamacppRepository {
					continue
				}
				dir := strings.Trim(vars["model_directory"], "/")
				if dir == "" {
					continue
				}
				d := ggufDeclaration{directory: dir, filename: ggufBasename(vars["model_url"]), modelID: m.ID, multimodal: vars["model_mmproj_url"] != ""}
				if !containsDecl(decls, d) {
					decls = append(decls, d)
				}
			}
		}
	}
	return decls
}

func containsDecl(decls []ggufDeclaration, d ggufDeclaration) bool {
	for _, x := range decls {
		if x == d {
			return true
		}
	}
	return false
}

// ggufBasename is the GGUF file a model_url pins, either as a file URL or as the last field of a compact key.
func ggufBasename(modelURL string) string {
	base := lastSegment(modelURL)
	if i := strings.LastIndex(base, ":"); i != -1 {
		base = base[i+1:]
	}
	if strings.HasSuffix(base, ggufSuffix) {
		return base
	}
	return ""
}

// ggufModelName: the tree-relative path for a user record, the file stem otherwise.
func ggufModelName(relPath string, rec *downloadRecord) string {
	if rec != nil && rec.origin == recordOriginUser {
		return strings.TrimSuffix(relPath, ggufSuffix)
	}
	return strings.TrimSuffix(path.Base(relPath), ggufSuffix)
}

// modelSubdir is the models_repository path relative to the models root.
func modelSubdir(repo string) string {
	const marker = "/models/"
	if i := strings.LastIndex(repo, marker); i != -1 {
		return repo[i+len(marker):]
	}
	return strings.TrimPrefix(repo, "models/")
}

var handlerRuntimes = map[string]string{
	"ai-hub-handler": "qnn",
	"ei-handler":     "edge-impulse-sdk",
	hfHandlerID:      "llamacpp",
}

var handlerPublishers = map[string]string{
	"ai-hub-handler": "qualcomm-ai-hub",
	"ei-handler":     "edge-impulse",
}

// modelPublisher: the catalog's metadata wins, then the HF repository owner, then the handler's publisher.
func modelPublisher(handler string, metadata map[string]string, modelURL, modelDirectory string) string {
	if declared := metadata["model_publisher"]; declared != "" {
		return declared
	}
	if handler == hfHandlerID {
		return hfPublisher(modelURL, modelDirectory)
	}
	return handlerPublishers[handler]
}

func hfPublisher(modelURL, modelDirectory string) string {
	repoID, ok := hfRepoID(modelURL)
	if !ok {
		repoID = strings.Trim(modelDirectory, "/")
	}
	owner, _, found := strings.Cut(repoID, "/")
	if !found || owner == "" {
		return ""
	}
	return owner
}

// hfRepoID reads a huggingface.co URL or a compact key [<model_type>:]<repo_id>[:<quant>[:<mmproj_quant>]].
func hfRepoID(modelURL string) (string, bool) {
	modelURL = strings.TrimSpace(modelURL)
	if modelURL == "" {
		return "", false
	}
	if strings.HasPrefix(modelURL, "http://") || strings.HasPrefix(modelURL, "https://") {
		u, err := url.Parse(modelURL)
		if err != nil || strings.ToLower(u.Host) != "huggingface.co" {
			return "", false
		}
		var segments []string
		for _, s := range strings.Split(u.EscapedPath(), "/") {
			if s == "" {
				continue
			}
			if unescaped, err := url.PathUnescape(s); err == nil {
				s = unescaped
			}
			segments = append(segments, s)
		}
		marker := len(segments)
		for i, s := range segments {
			if s == "resolve" || s == "blob" {
				marker = i
				break
			}
		}
		if marker < 1 || marker > 2 {
			return "", false
		}
		return strings.Join(segments[:marker], "/"), true
	}
	fields := strings.Split(modelURL, ":")
	repoID := fields[0]
	if len(fields) > 3 || (len(fields) == 3 && !strings.Contains(fields[0], "/")) {
		repoID = fields[1]
	}
	return repoID, repoID != ""
}

func lastSegment(u string) string {
	u, _, _ = strings.Cut(u, "?")
	u = strings.TrimRight(u, "/")
	return u[strings.LastIndex(u, "/")+1:]
}

// splitExt drops the extension the way Python's os.path.splitext does, keeping a leading-dot name whole.
func splitExt(name string) string {
	ext := path.Ext(name)
	if ext == "" || strings.TrimLeft(name, ".") == strings.TrimLeft(ext, ".") {
		return name
	}
	return strings.TrimSuffix(name, ext)
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}

func anyString(v any) string {
	switch s := v.(type) {
	case nil:
		return ""
	case string:
		return s
	default:
		return fmt.Sprint(s)
	}
}
