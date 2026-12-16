// This file is part of arduino-app-cli.
//
// SPDX-FileCopyrightText: Arduino s.r.l. and/or its affiliated companies
// SPDX-License-Identifier: GPL-3.0-or-later

package modelsindex

// The model listing, built from the models directory (docs/adr/0001-go-model-listing.md).

import (
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// listedModel is what the disk says about one model: a curated one, or a GGUF found under llamacpp.
type listedModel struct {
	id          string
	name        string
	curated     bool
	installed   bool
	downloading bool
	diskSizeMB  *float64
	record      *downloadRecord
	mmproj      string
	runtime     string
	publisher   string

	// Only for a scanned GGUF: what matches it to a declaration.
	relDir     string
	filename   string
	multimodal bool
}

type scanner struct {
	modelsDir string
	board     string
	records   recordReader
	dirs      map[string][]os.DirEntry
}

func newScanner(modelsDir, board string) *scanner {
	abs, err := filepath.Abs(modelsDir)
	if err != nil {
		abs = filepath.Clean(modelsDir)
	}
	return &scanner{modelsDir: abs, board: board, records: recordReader{}, dirs: map[string][]os.DirEntry{}}
}

// list mirrors build_listing of list_models.py: curated models first, then the llamacpp scan merged into them.
func (s *scanner) list(curated []AIModel, decls []ggufDeclaration) []*listedModel {
	results := make([]*listedModel, 0, len(curated))
	byID := make(map[string]*listedModel, len(curated))
	for _, m := range curated {
		entry, ok := s.curatedStatus(m)
		if !ok {
			continue
		}
		results = append(results, entry)
		byID[entry.id] = entry
	}

	taken := map[string]bool{}
	for _, m := range s.scanLlamacpp(decls) {
		declaredID := declaredModelID(decls, m.relDir, m.filename, taken, m.multimodal)
		if existing := byID[declaredID]; declaredID != "" && existing != nil {
			taken[declaredID] = true
			existing.installed = m.installed
			existing.downloading = m.downloading
			existing.diskSizeMB = m.diskSizeMB
			if m.mmproj != "" {
				existing.mmproj = m.mmproj
			}
			if m.record != nil && existing.record == nil {
				existing.record = m.record
			}
			continue
		}
		if _, clash := byID[m.id]; clash {
			qualified := m.name
			if m.relDir != "" {
				qualified = m.relDir + "/" + m.name
			}
			m.id = "llamacpp:" + qualified
			m.name = qualified
		}
		results = append(results, m)
		byID[m.id] = m
	}
	return results
}

func declaredModelID(decls []ggufDeclaration, relDir, filename string, taken map[string]bool, multimodal bool) string {
	for _, d := range decls {
		if !taken[d.modelID] && d.covers(relDir, filename, multimodal) {
			return d.modelID
		}
	}
	return ""
}

// platformVariables takes the board's platform, else the first one; false when the model declares none.
func platformVariables(d *ModelDeployment, board string) (map[string]string, bool) {
	var first map[string]string
	found := false
	for _, platform := range d.Variables {
		for _, name := range sortedKeys(platform) {
			vars := platform[name].Variables
			if vars == nil {
				vars = map[string]string{}
			}
			if board != "" && name == board {
				return vars, true
			}
			if !found {
				first, found = vars, true
			}
		}
	}
	return first, found
}

func (s *scanner) curatedStatus(m AIModel) (*listedModel, bool) {
	d := m.Deployment
	if d == nil {
		return nil, false
	}
	entry := &listedModel{id: m.ID, name: m.Name, curated: true, runtime: handlerRuntimes[d.Handler]}
	if d.PreLoaded {
		entry.installed = true
		entry.publisher = modelPublisher(d.Handler, m.Metadata, "", "")
		return entry, true
	}
	vars, ok := platformVariables(d, s.board)
	if !ok {
		return nil, false
	}
	entry.publisher = modelPublisher(d.Handler, m.Metadata, vars["model_url"], vars["model_directory"])

	modelDir := vars["model_directory"]
	if modelDir == "" {
		modelDir = buildModelDirectory(vars)
	}
	if modelDir == "" {
		modelDir = splitExt(vars["model_name"])
	}
	if modelDir == "" {
		return entry, true
	}

	searchDir := s.modelsDir
	if sub := modelSubdir(vars["models_repository"]); sub != "" {
		searchDir = filepath.Join(searchDir, sub)
	}
	exists, found := s.modelExists(searchDir, modelDir)
	marker := readMarker(filepath.Join(searchDir, modelDir, markerName))
	entry.downloading = marker != nil && !marker.blank
	entry.installed = exists && !entry.downloading
	if entry.installed {
		if b, ok := pathSizeBytes(found); ok {
			mb := sizeMB(b)
			entry.diskSizeMB = &mb
		}
	}

	if dir := filepath.Join(searchDir, modelDir); isDir(dir) {
		entry.record = recordForModelID(s.records.read(dir), m.ID)
	} else if exists {
		if !isDir(found) {
			found = filepath.Dir(found)
		}
		entry.record = recordForModelID(s.records.read(found), m.ID)
	}
	return entry, true
}

func buildModelDirectory(vars map[string]string) string {
	parts := []string{vars["model_name"], vars["model_type"], vars["quantization"], vars["chipset"]}
	if slices.Contains(parts, "") {
		return ""
	}
	return strings.Join(parts, "-")
}

// modelExists: an exact name first, then a directory starting with it (a "_proxy" suffix, "-" read as "_").
func (s *scanner) modelExists(searchDir, modelDir string) (bool, string) {
	full := filepath.Join(searchDir, modelDir)
	entries, ok := s.readDir(searchDir)
	if !ok {
		return false, full
	}
	for _, e := range entries {
		if e.Name() == modelDir {
			return hasModelContent(full), full
		}
	}
	normalized := strings.ReplaceAll(modelDir, "-", "_")
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if strings.HasPrefix(e.Name(), modelDir) || strings.HasPrefix(strings.ReplaceAll(e.Name(), "-", "_"), normalized) {
			matched := filepath.Join(searchDir, e.Name())
			return hasModelContent(matched), matched
		}
	}
	return false, full
}

func (s *scanner) readDir(dir string) ([]os.DirEntry, bool) {
	if entries, ok := s.dirs[dir]; ok {
		return entries, entries != nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		entries = nil
	}
	s.dirs[dir] = entries
	return entries, entries != nil
}

// hasModelContent: a file, or a directory holding more than a marker and a record.
func hasModelContent(p string) bool {
	info, err := os.Stat(p)
	if err != nil {
		return false
	}
	if info.Mode().IsRegular() {
		return true
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(entries, func(e os.DirEntry) bool { return !isBookkeeping(e.Name()) })
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// scanLlamacpp mirrors find_llamacpp_models: each GGUF is a text model, and a multimodal one too when an mmproj sits next to it.
func (s *scanner) scanLlamacpp(decls []ggufDeclaration) []*listedModel {
	base := filepath.Join(s.modelsDir, llamacppRepository)
	if !isDir(base) {
		return nil
	}
	var results []*listedModel
	walkDirs(base, func(root string, files []string) {
		results = append(results, s.scanDir(base, root, files, decls)...)
	})
	return results
}

// walkDirs visits base and its subdirectories top-down, without following symlinked directories, as os.walk does.
func walkDirs(root string, visit func(dir string, files []string)) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	var files, dirs []string
	for _, e := range entries {
		if e.Type()&os.ModeSymlink != 0 && isDir(filepath.Join(root, e.Name())) {
			continue
		}
		if e.IsDir() {
			dirs = append(dirs, e.Name())
		} else {
			files = append(files, e.Name())
		}
	}
	visit(root, files)
	for _, d := range dirs {
		walkDirs(filepath.Join(root, d), visit)
	}
}

func (s *scanner) scanDir(base, root string, files []string, decls []ggufDeclaration) []*listedModel {
	var ggufs []string
	for _, f := range files {
		if strings.HasSuffix(f, ggufSuffix) {
			ggufs = append(ggufs, f)
		}
	}
	slices.Sort(ggufs)
	marker := readMarker(filepath.Join(root, markerName))
	if len(ggufs) == 0 && marker == nil {
		return nil
	}
	relDir, _ := filepath.Rel(base, root)
	relDir = filepath.ToSlash(relDir)
	if relDir == "." {
		relDir = ""
	}
	mmproj := ""
	for _, f := range ggufs {
		if strings.Contains(f, "mmproj") {
			mmproj = filepath.Join(root, f)
			break
		}
	}
	markerMultimodal := marker != nil && marker.multimodal()
	runtime := handlerRuntimes[hfHandlerID]

	var results []*listedModel
	markerListed := false
	for _, f := range ggufs {
		if strings.Contains(f, "mmproj") {
			continue
		}
		full := filepath.Join(root, f)
		relPath := f
		if relDir != "" {
			relPath = relDir + "/" + f
		}
		record := s.records.fileRecord(full, base, nil)
		kinds := s.records.fileKinds(full, base)

		variants := []bool{false}
		if mmproj != "" {
			variants = append(variants, true)
		}
		for _, multimodal := range variants {
			modelFiles := []string{full}
			if multimodal {
				modelFiles = append(modelFiles, mmproj)
			}
			downloading := marker != nil && slices.ContainsFunc(modelFiles, func(p string) bool { return marker.covers(filepath.Base(p)) })
			if downloading && multimodal == markerMultimodal {
				markerListed = true
			}
			installed := !downloading && (!kinds.any() || kinds.has(multimodal))
			name := ggufModelName(relPath, record)
			if record == nil && downloading && !anyDeclarationCovers(decls, relDir, f, multimodal) {
				// Landed by a download in flight, whose record comes last: the id the finished install will get.
				name = strings.TrimSuffix(relPath, ggufSuffix)
			}
			if multimodal {
				name += multimodalSuffix
			}
			mm := multimodal
			own := s.records.fileRecord(full, base, &mm)
			if own == nil && !multimodal && kinds.text {
				own = record
			}
			var publisherMarker *downloadMarker
			if downloading {
				publisherMarker = marker
			}
			entry := &listedModel{
				id:          "llamacpp:" + name,
				name:        name,
				installed:   installed,
				downloading: downloading,
				record:      own,
				runtime:     runtime,
				publisher:   scannedPublisher(own, publisherMarker, relDir),
				relDir:      relDir,
				filename:    f,
				multimodal:  multimodal,
			}
			if b, ok := pathsSizeBytes(modelFiles); ok && installed {
				mb := sizeMB(b)
				entry.diskSizeMB = &mb
			}
			if multimodal {
				entry.mmproj = mmproj
			}
			results = append(results, entry)
		}
	}

	if marker != nil && !markerListed {
		// A download with nothing of its model on disk yet.
		name := marker.llamacppName(root)
		filename := ggufBasename(marker.modelURL)
		if !anyDeclarationCovers(decls, relDir, filename, markerMultimodal) && relDir != "" {
			name = relDir + "/" + name
		}
		if markerMultimodal {
			name += multimodalSuffix
		}
		var record *downloadRecord
		if filename != "" {
			var mm *bool
			if markerMultimodal {
				mm = &markerMultimodal
			}
			record = s.records.fileRecord(filepath.Join(root, filename), base, mm)
		}
		results = append(results, &listedModel{
			id:          "llamacpp:" + name,
			name:        name,
			downloading: true,
			record:      record,
			runtime:     runtime,
			publisher:   scannedPublisher(record, marker, relDir),
			relDir:      relDir,
			filename:    filename,
			multimodal:  markerMultimodal,
		})
	}
	return results
}

// scannedPublisher reads the inputs of the record, then the marker, then the directory the file sits in.
func scannedPublisher(rec *downloadRecord, marker *downloadMarker, relDir string) string {
	if rec != nil && rec.inputs != nil {
		if p := modelPublisher(hfHandlerID, nil, rec.inputs["model_url"], rec.inputs["model_directory"]); p != "" {
			return p
		}
	}
	if marker != nil {
		if p := modelPublisher(hfHandlerID, nil, marker.modelURL, marker.modelDirectory); p != "" {
			return p
		}
	}
	return modelPublisher(hfHandlerID, nil, "", relDir)
}

// apply writes what the disk says onto the model, as the container's listing used to.
func (e *listedModel) apply(m *AIModel) {
	switch {
	case e.downloading:
		m.Status = DownloadingStatus
	case e.installed:
		m.Status = InstalledStatus
	default:
		m.Status = NotInstalledStatus
	}
	if e.record != nil {
		m.setSourceURL(e.record.inputs["model_url"])
	}
	m.setMetadata(map[string]string{"runtime": e.runtime, "publisher": e.publisher})
	if e.installed && e.diskSizeMB != nil && *e.diskSizeMB > 0 {
		m.Size = mbToBytes(*e.diskSizeMB)
	}
}

// userModel turns a scanned GGUF into a user model (HF), when its record can drive a re-download or a delete.
func (h *HandlersIndex) userModel(e *listedModel) (AIModel, bool) {
	if e.curated {
		return AIModel{}, false
	}
	rec := e.record
	if rec == nil || rec.handler == "" || len(rec.inputs) == 0 {
		slog.Warn("skipping model with no download record", "model", e.id)
		return AIModel{}, false
	}
	if rec.modelID != e.id {
		// One record per repository directory: another quantization's variables would re-download the wrong file.
		slog.Warn("skipping model whose download record names another model", "model", e.id, "record", rec.modelID)
		return AIModel{}, false
	}
	if _, ok := h.GetHandlerByID(rec.handler); !ok {
		slog.Warn("skipping model with unknown handler", "model", e.id, "handler", rec.handler)
		return AIModel{}, false
	}
	return AIModel{
		ID:     e.id,
		Name:   e.name,
		Origin: UserOrigin,
		Bricks: bricksForMultimodal(e.mmproj),
		Deployment: &ModelDeployment{
			Handler: rec.handler,
			Variables: []map[string]PlatformDeploymentConfig{
				{h.configEnv["BOARD_NAME"]: {Variables: rec.inputs}},
			},
		},
	}, true
}
