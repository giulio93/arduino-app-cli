// This file is part of arduino-app-cli.
//
// SPDX-FileCopyrightText: Arduino s.r.l. and/or its affiliated companies
// SPDX-License-Identifier: GPL-3.0-or-later

package modelsindex

// Cases ported from containers/bricks/models-downloader/tests/test_list_models.py in
// app-bricks-py: the listing reads what the Python handlers write, so it keeps their rules.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makeFile(t *testing.T, p string, size int) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
	require.NoError(t, os.WriteFile(p, make([]byte, size), 0o600))
}

func writeText(t *testing.T, p, text string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
	require.NoError(t, os.WriteFile(p, []byte(text), 0o600))
}

// recordYAML is a one-record ".arduino_metadata.yaml"; inputs are "key: value" lines.
func recordYAML(id, origin string, files []string, inputs ...string) string {
	var b strings.Builder
	b.WriteString("models:\n- handler: hf-handler\n")
	if id != "" {
		fmt.Fprintf(&b, "  model_id: %q\n", id)
	}
	fmt.Fprintf(&b, "  model_origin: %s\n  files: [%s]\n", origin, strings.Join(files, ", "))
	if len(inputs) > 0 {
		b.WriteString("  inputs:\n")
		for _, in := range inputs {
			b.WriteString("    " + in + "\n")
		}
	}
	return b.String()
}

func catalog(t *testing.T, text string) []AIModel {
	t.Helper()
	var list assetsModelList
	require.NoError(t, yaml.Unmarshal([]byte(text), &list))
	var models []AIModel
	for _, m := range list.Models {
		for _, model := range m {
			models = append(models, model)
		}
	}
	return models
}

func listing(t *testing.T, modelsDir, board, catalogYAML string) map[string]*listedModel {
	t.Helper()
	models := catalog(t, catalogYAML)
	byID := map[string]*listedModel{}
	for _, e := range newScanner(modelsDir, board).list(models, declaredGGUFs(models)) {
		require.NotContains(t, byID, e.id, "listed twice")
		byID[e.id] = e
	}
	return byID
}

func scan(t *testing.T, modelsDir string) map[string]*listedModel {
	t.Helper()
	byID := map[string]*listedModel{}
	for _, e := range newScanner(modelsDir, "").scanLlamacpp(nil) {
		byID[e.id] = e
	}
	return byID
}

func keys(m map[string]*listedModel) []string { return sortedKeys(m) }

const sampleCatalog = `models:
 - "llamacpp:gemma-4-E2B_q4_0-it":
    name: "Gemma 4 E2B"
    supported_boards: ["ventunoq"]
    deployment:
      handler: "hf-handler"
      platforms:
        - ventunoq:
            variables:
              model_url: "https://huggingface.co/google/gemma-4-E2B-it-qat-q4_0-gguf/blob/main/gemma-4-E2B_q4_0-it.gguf"
              models_repository: "llamacpp"
              model_directory: "google/gemma-4-E2B-it-qat-q4_0-gguf"
    metadata:
      model_size_mb: 3430
 - "ei:other-model":
    name: "Other"
    supported_boards: ["ventunoq"]
    deployment:
      handler: "ei-handler"
      platforms:
        - ventunoq:
            variables:
              models_repository: "models/edge-impulse"
              model_name: "other-model.eim"
`

const gemmaID = "llamacpp:gemma-4-E2B_q4_0-it"

var gemmaRepo = filepath.Join("llamacpp", "google", "gemma-4-E2B-it-qat-q4_0-gguf")

const gemmaRecord = `models:
- handler: hf-handler
  model_id: llamacpp:gemma-4-E2B_q4_0-it
  model_origin: built_in
  files:
  - gemma-4-E2B_q4_0-it.gguf
  inputs:
    model_url: "https://huggingface.co/google/gemma-4-E2B-it-qat-q4_0-gguf/blob/main/gemma-4-E2B_q4_0-it.gguf"
    models_repository: llamacpp
    model_directory: google/gemma-4-E2B-it-qat-q4_0-gguf
`

func installGemma(t *testing.T, modelsDir, record string) {
	t.Helper()
	repo := filepath.Join(modelsDir, gemmaRepo)
	makeFile(t, filepath.Join(repo, "gemma-4-E2B_q4_0-it.gguf"), 1024)
	if record != "" {
		writeText(t, filepath.Join(repo, recordName), record)
	}
}

func TestModelSubdir(t *testing.T) {
	for repo, want := range map[string]string{
		"/var/lib/arduino-app-cli/models/audio-analytics/tts": "audio-analytics/tts",
		"/var/lib/arduino-app-cli/models/genai":               "genai",
		"models/genai":                                        "genai",
		"models/audio-analytics/asr":                          "audio-analytics/asr",
		"llamacpp":                                            "llamacpp",
		"":                                                    "",
	} {
		assert.Equal(t, want, modelSubdir(repo), repo)
	}
}

func TestBuildModelDirectory(t *testing.T) {
	assert.Equal(t, "yolo-object_detection-w8a8-qcs6490", buildModelDirectory(map[string]string{
		"model_name": "yolo", "model_type": "object_detection", "quantization": "w8a8", "chipset": "qcs6490",
	}))
	assert.Empty(t, buildModelDirectory(map[string]string{"model_name": "yolo"}))
}

func TestPathSize(t *testing.T) {
	dir := t.TempDir()
	makeFile(t, filepath.Join(dir, "a.bin"), 1024*1024)
	makeFile(t, filepath.Join(dir, "sub", "b.bin"), 1024*1024)
	writeText(t, filepath.Join(dir, recordName), "models: []\n")
	writeText(t, filepath.Join(dir, markerName), "{}")
	b, ok := pathSizeBytes(dir)
	require.True(t, ok)
	assert.Equal(t, 2.0, sizeMB(b), "bookkeeping files are not model content")

	_, ok = pathSizeBytes(filepath.Join(dir, "nope"))
	assert.False(t, ok)

	// Summed in bytes, rounded once: per-file rounding would drift.
	makeFile(t, filepath.Join(dir, "x", "m.gguf"), 3*1024+1)
	makeFile(t, filepath.Join(dir, "x", "mmproj.gguf"), 3*1024+1)
	b, ok = pathsSizeBytes([]string{filepath.Join(dir, "x", "m.gguf"), filepath.Join(dir, "x", "mmproj.gguf")})
	require.True(t, ok)
	assert.Equal(t, 0.01, sizeMB(b))
}

func TestModelExists(t *testing.T) {
	t.Run("exact match", func(t *testing.T) {
		base := t.TempDir()
		makeFile(t, filepath.Join(base, "edge-impulse", "my-model", "my-model.eim"), 1)
		exists, p := newScanner(base, "").modelExists(filepath.Join(base, "edge-impulse"), "my-model")
		assert.True(t, exists)
		assert.Equal(t, filepath.Join(base, "edge-impulse", "my-model"), p)
	})

	t.Run("a hyphen reads as an underscore, and a suffix is allowed", func(t *testing.T) {
		base := t.TempDir()
		makeFile(t, filepath.Join(base, "my_model_proxy", "weights.bin"), 1)
		exists, p := newScanner(base, "").modelExists(base, "my-model")
		assert.True(t, exists)
		assert.True(t, strings.HasSuffix(p, "my_model_proxy"))
	})

	t.Run("missing", func(t *testing.T) {
		exists, _ := newScanner(t.TempDir(), "").modelExists(t.TempDir(), "absent")
		assert.False(t, exists)
	})

	t.Run("a folder with only a record or a marker is not an install", func(t *testing.T) {
		base := t.TempDir()
		writeText(t, filepath.Join(base, "a", recordName), "handler: ei-handler\n")
		writeText(t, filepath.Join(base, "b", markerName), "{}")
		for _, dir := range []string{"a", "b"} {
			exists, _ := newScanner(base, "").modelExists(base, dir)
			assert.False(t, exists, dir)
		}
	})

	t.Run("a blank marker does not make a curated model downloading", func(t *testing.T) {
		base := t.TempDir()
		makeFile(t, filepath.Join(base, "edge-impulse", "dl", "x"), 1)
		writeText(t, filepath.Join(base, "edge-impulse", "dl", markerName), "{}")
		listed := listing(t, base, "ventunoq", `models:
 - "ei:dl":
    deployment:
      handler: "ei-handler"
      platforms: [{ventunoq: {variables: {models_repository: "edge-impulse", model_directory: "dl"}}}]
`)
		assert.True(t, listed["ei:dl"].installed)
		assert.False(t, listed["ei:dl"].downloading)
	})

	t.Run("a file", func(t *testing.T) {
		base := t.TempDir()
		makeFile(t, filepath.Join(base, "model.eim"), 1)
		exists, _ := newScanner(base, "").modelExists(base, "model.eim")
		assert.True(t, exists)
	})
}

func TestMarker(t *testing.T) {
	dir := t.TempDir()
	assert.Nil(t, readMarker(filepath.Join(dir, markerName)))

	writeText(t, filepath.Join(dir, markerName), "some/legacy-dir\n")
	assert.Equal(t, "some/legacy-dir", readMarker(filepath.Join(dir, markerName)).modelDirectory, "the plaintext marker")

	writeText(t, filepath.Join(dir, markerName), "")
	assert.NotNil(t, readMarker(filepath.Join(dir, markerName)), "an empty marker still marks a download")

	t.Run("names a pending download", func(t *testing.T) {
		for _, tt := range []struct {
			marker downloadMarker
			want   string
		}{
			{downloadMarker{modelURL: "https://huggingface.co/google/gemma-4-E2B-it-qat-q4_0-gguf/blob/main/gemma-4-E2B_q4_0-it.gguf"}, "gemma-4-E2B_q4_0-it"},
			{downloadMarker{modelURL: "https://example.com/path/some-model"}, "some-model"},
			{downloadMarker{modelDirectory: "google/gemma-4-E2B-it-qat-q4_0-gguf"}, "gemma-4-E2B-it-qat-q4_0-gguf"},
			{downloadMarker{}, "leftover"},
		} {
			assert.Equal(t, tt.want, tt.marker.llamacppName(filepath.Join("models", "llamacpp", "leftover")))
		}
	})

	t.Run("covers only the files it names", func(t *testing.T) {
		m := downloadMarker{filePatterns: []string{"*Q3_K_S*.gguf"}}
		assert.True(t, m.covers("Qwen3-0.6B-Q3_K_S.gguf"))
		assert.False(t, m.covers("Qwen3-0.6B-Q4_0.gguf"))
		assert.True(t, (&downloadMarker{}).covers("Qwen3-0.6B-Q4_0.gguf"), "no field: the whole folder")
	})

	t.Run("a pattern list that is not a list covers the whole folder", func(t *testing.T) {
		writeText(t, filepath.Join(dir, markerName), `{"file_patterns": "*.gguf"}`)
		assert.True(t, readMarker(filepath.Join(dir, markerName)).covers("Qwen3-0.6B-Q4_0.gguf"))
	})
}

func TestGGUFBasename(t *testing.T) {
	url := "https://huggingface.co/org/repo/blob/main/model-Q4_0.gguf"
	assert.Equal(t, "model-Q4_0.gguf", ggufBasename(url))
	assert.Equal(t, "model-Q4_0.gguf", ggufBasename(url+"?download=true"))
	assert.Equal(t, "model-Q4_0.gguf", ggufBasename("llamacpp:org/repo:model-Q4_0.gguf"))
	assert.Empty(t, ggufBasename("llamacpp:org/repo:Q4_K_M"))
	assert.Empty(t, ggufBasename("org/repo"))
	assert.Empty(t, ggufBasename(""))
}

func TestHFPublisher(t *testing.T) {
	for _, tt := range []struct{ url, dir, want string }{
		{"https://huggingface.co/unsloth/gemma-3-1b-it-GGUF/resolve/main/x.gguf", "", "unsloth"},
		{"https://huggingface.co/unsloth/gemma-3-1b-it-GGUF", "", "unsloth"},
		{"Qwen/Qwen3-8B-GGUF:Q8_0", "custom-dir", "Qwen"},
		{"llamacpp:org/repo:Q4_0", "", "org"},
		{"llamacpp:org/repo:Q4_0:F16", "", "org"},
		{"", "unsloth/gemma-3-1b-it-GGUF", "unsloth"},
		{"", "gpt2", ""},
		{"https://example.com/a/b", "owner/repo", "owner"},
	} {
		assert.Equal(t, tt.want, hfPublisher(tt.url, tt.dir), tt.url)
	}
}

func TestScanLlamacpp(t *testing.T) {
	t.Run("a user record names the model by its path", func(t *testing.T) {
		base := t.TempDir()
		repo := filepath.Join(base, "llamacpp", "repo")
		makeFile(t, filepath.Join(repo, "model-a.gguf"), 1024)
		writeText(t, filepath.Join(repo, recordName), recordYAML("llamacpp:whatever", "user", []string{"model-a.gguf"}))
		listed := scan(t, base)
		require.Equal(t, []string{"llamacpp:repo/model-a"}, keys(listed))
		e := listed["llamacpp:repo/model-a"]
		assert.Equal(t, "repo/model-a", e.name)
		assert.True(t, e.installed)
		assert.False(t, e.downloading)
		assert.Empty(t, e.mmproj)
		assert.False(t, e.curated)
	})

	t.Run("no record, or a built-in one, keeps the stem", func(t *testing.T) {
		base := t.TempDir()
		makeFile(t, filepath.Join(base, "llamacpp", "repo", "model-a.gguf"), 1024)
		makeFile(t, filepath.Join(base, "llamacpp", "other", "model-b.gguf"), 1024)
		writeText(t, filepath.Join(base, "llamacpp", "other", recordName), recordYAML("llamacpp:model-b", "built_in", []string{"model-b.gguf"}))
		assert.Equal(t, []string{"llamacpp:model-a", "llamacpp:model-b"}, keys(scan(t, base)))
	})

	t.Run("a GGUF with a projector is two models", func(t *testing.T) {
		base := t.TempDir()
		repo := filepath.Join(base, "llamacpp", "moondream", "moondream2-gguf")
		makeFile(t, filepath.Join(repo, "moondream2-text-model-f16.gguf"), 1024*1024)
		makeFile(t, filepath.Join(repo, "moondream2-mmproj-f16.gguf"), 512*1024)
		listed := scan(t, base)
		text, multimodal := listed["llamacpp:moondream2-text-model-f16"], listed["llamacpp:moondream2-text-model-f16-multimodal"]
		require.NotNil(t, text)
		require.NotNil(t, multimodal)
		assert.Len(t, listed, 2)
		assert.Empty(t, text.mmproj)
		assert.Equal(t, 1.0, *text.diskSizeMB)
		assert.True(t, strings.HasSuffix(multimodal.mmproj, "moondream2-mmproj-f16.gguf"))
		assert.Equal(t, 1.5, *multimodal.diskSizeMB)
	})

	t.Run("a marker makes the file downloading", func(t *testing.T) {
		base := t.TempDir()
		repo := filepath.Join(base, "llamacpp", "repo", "model-gguf")
		makeFile(t, filepath.Join(repo, "model-b.gguf"), 1024)
		writeText(t, filepath.Join(repo, markerName), `{"status":"downloading","handler":"hf-handler"}`)
		listed := scan(t, base)
		require.Len(t, listed, 1)
		for _, e := range listed {
			assert.False(t, e.installed)
			assert.True(t, e.downloading)
			assert.Nil(t, e.diskSizeMB)
		}
	})

	t.Run("a marker in an empty folder is a pending download", func(t *testing.T) {
		base := t.TempDir()
		writeText(t, filepath.Join(base, "llamacpp", "google", "gemma-4-E2B-it-qat-q4_0-gguf", markerName),
			`{"model_url":"https://huggingface.co/google/gemma-4-E2B-it-qat-q4_0-gguf/blob/main/gemma-4-E2B_q4_0-it.gguf"}`)
		listed := scan(t, base)
		e := listed["llamacpp:google/gemma-4-E2B-it-qat-q4_0-gguf/gemma-4-E2B_q4_0-it"]
		require.NotNil(t, e, "qualified by location: the id the finished install gets")
		assert.Len(t, listed, 1)
		assert.False(t, e.installed)
		assert.True(t, e.downloading)
		assert.Equal(t, "google", e.publisher)
	})

	t.Run("a marker leaves another quantization installed", func(t *testing.T) {
		base := t.TempDir()
		repo := filepath.Join(base, "llamacpp", "unsloth", "Qwen3-0.6B-GGUF")
		makeFile(t, filepath.Join(repo, "Qwen3-0.6B-Q4_0.gguf"), 1024)
		writeText(t, filepath.Join(repo, recordName), recordYAML("llamacpp:whatever", "user", []string{"Qwen3-0.6B-Q4_0.gguf"}))
		writeText(t, filepath.Join(repo, markerName),
			`{"model_url":"https://huggingface.co/unsloth/Qwen3-0.6B-GGUF/blob/main/Qwen3-0.6B-Q3_K_S.gguf","file_patterns":["*Q3_K_S*.gguf"]}`)
		listed := scan(t, base)
		installed := listed["llamacpp:unsloth/Qwen3-0.6B-GGUF/Qwen3-0.6B-Q4_0"]
		require.NotNil(t, installed)
		assert.True(t, installed.installed)
		assert.False(t, installed.downloading)
		pending := listed["llamacpp:unsloth/Qwen3-0.6B-GGUF/Qwen3-0.6B-Q3_K_S"]
		require.NotNil(t, pending)
		assert.True(t, pending.downloading)
	})

	t.Run("a marker for a GGUF on disk lists it once", func(t *testing.T) {
		base := t.TempDir()
		repo := filepath.Join(base, "llamacpp", "unsloth", "Qwen3-0.6B-GGUF")
		makeFile(t, filepath.Join(repo, "Qwen3-0.6B-Q3_K_S.gguf"), 1024)
		writeText(t, filepath.Join(repo, markerName), `{"file_patterns":["*Q3_K_S*.gguf"]}`)
		listed := scan(t, base)
		require.Equal(t, []string{"llamacpp:unsloth/Qwen3-0.6B-GGUF/Qwen3-0.6B-Q3_K_S"}, keys(listed))
		assert.True(t, listed["llamacpp:unsloth/Qwen3-0.6B-GGUF/Qwen3-0.6B-Q3_K_S"].downloading)
	})

	t.Run("no llamacpp directory", func(t *testing.T) {
		assert.Empty(t, scan(t, t.TempDir()))
	})

	t.Run("publisher", func(t *testing.T) {
		base := t.TempDir()
		makeFile(t, filepath.Join(base, "llamacpp", "custom-dir", "Qwen3-8B-Q8_0.gguf"), 1)
		writeText(t, filepath.Join(base, "llamacpp", "custom-dir", recordName),
			recordYAML("llamacpp:x", "user", []string{"Qwen3-8B-Q8_0.gguf"}, "model_url: Qwen/Qwen3-8B-GGUF:Q8_0", "model_directory: custom-dir"))
		makeFile(t, filepath.Join(base, "llamacpp", "unsloth", "gemma-3-1b-it-GGUF", "gemma-3-1b-it-Q4_0.gguf"), 1)
		makeFile(t, filepath.Join(base, "llamacpp", "gpt2", "gpt2-Q4_0.gguf"), 1)
		writeText(t, filepath.Join(base, "llamacpp", "some-dir", markerName),
			`{"model_url":"https://huggingface.co/TheBloke/Mistral-GGUF/blob/main/mistral.Q4_0.gguf"}`)
		listed := scan(t, base)
		assert.Equal(t, "Qwen", listed["llamacpp:custom-dir/Qwen3-8B-Q8_0"].publisher, "from the record")
		assert.Equal(t, "unsloth", listed["llamacpp:gemma-3-1b-it-Q4_0"].publisher, "from the location")
		assert.Empty(t, listed["llamacpp:gpt2-Q4_0"].publisher, "a canonical repository has no owner")
		assert.Equal(t, "TheBloke", listed["llamacpp:some-dir/mistral.Q4_0"].publisher, "from the marker")
		for _, e := range listed {
			assert.Equal(t, "llamacpp", e.runtime)
		}
	})

	t.Run("each quantization carries its own record, never a sibling's", func(t *testing.T) {
		base := t.TempDir()
		repo := filepath.Join(base, "llamacpp", "unsloth", "Qwen3-0.6B-GGUF")
		makeFile(t, filepath.Join(repo, "Qwen3-0.6B-Q4_0.gguf"), 1)
		makeFile(t, filepath.Join(repo, "Qwen3-0.6B-Q8_0.gguf"), 1)
		makeFile(t, filepath.Join(repo, "Qwen3-0.6B-Q2_K.gguf"), 1)
		writeText(t, filepath.Join(repo, recordName), `models:
- {handler: hf-handler, model_id: "llamacpp:unsloth/Qwen3-0.6B-GGUF/Qwen3-0.6B-Q4_0", model_origin: user, files: [Qwen3-0.6B-Q4_0.gguf], inputs: {model_url: "unsloth/Qwen3-0.6B-GGUF:Q4_0"}}
- {handler: hf-handler, model_id: "llamacpp:unsloth/Qwen3-0.6B-GGUF/Qwen3-0.6B-Q8_0", model_origin: user, files: [Qwen3-0.6B-Q8_0.gguf], inputs: {model_url: "unsloth/Qwen3-0.6B-GGUF:Q8_0"}}
`)
		listed := scan(t, base)
		for _, q := range []string{"Q4_0", "Q8_0"} {
			e := listed["llamacpp:unsloth/Qwen3-0.6B-GGUF/Qwen3-0.6B-"+q]
			require.NotNil(t, e, q)
			assert.Equal(t, "unsloth/Qwen3-0.6B-GGUF:"+q, e.record.inputs["model_url"])
		}
		unclaimed := listed["llamacpp:Qwen3-0.6B-Q2_K"]
		require.NotNil(t, unclaimed, "unrecorded: the stem, as an out-of-the-box model")
		assert.Nil(t, unclaimed.record)
	})

	t.Run("a pending download carries the record of a previous install", func(t *testing.T) {
		base := t.TempDir()
		repo := filepath.Join(base, gemmaRepo)
		writeText(t, filepath.Join(repo, markerName), `{"model_url":"https://hf/repo/gemma-4-E2B_q4_0-it.gguf"}`)
		writeText(t, filepath.Join(repo, recordName), gemmaRecord)
		listed := scan(t, base)
		require.Len(t, listed, 1)
		for _, e := range listed {
			assert.True(t, e.downloading)
			require.NotNil(t, e.record)
			assert.Equal(t, "hf-handler", e.record.handler)
		}
	})

	t.Run("the same file name in two repositories is two models", func(t *testing.T) {
		base := t.TempDir()
		for owner, size := range map[string]int{"unsloth": 1024 * 1024, "bartowski": 2 * 1024 * 1024} {
			repo := filepath.Join(base, "llamacpp", owner, "SmolLM2-GGUF")
			makeFile(t, filepath.Join(repo, "SmolLM2-Q4_K_M.gguf"), size)
			writeText(t, filepath.Join(repo, recordName), recordYAML("", "user", []string{"SmolLM2-Q4_K_M.gguf"}, "model_url: llamacpp:"+owner+"/SmolLM2-GGUF:Q4_K_M"))
		}
		listed := scan(t, base)
		require.Equal(t, []string{"llamacpp:bartowski/SmolLM2-GGUF/SmolLM2-Q4_K_M", "llamacpp:unsloth/SmolLM2-GGUF/SmolLM2-Q4_K_M"}, keys(listed))
		assert.Equal(t, 1.0, *listed["llamacpp:unsloth/SmolLM2-GGUF/SmolLM2-Q4_K_M"].diskSizeMB)
		assert.Equal(t, 2.0, *listed["llamacpp:bartowski/SmolLM2-GGUF/SmolLM2-Q4_K_M"].diskSizeMB)
		assert.Contains(t, listed["llamacpp:bartowski/SmolLM2-GGUF/SmolLM2-Q4_K_M"].record.inputs["model_url"], "bartowski")
	})

	t.Run("an ad-hoc GGUF with a projector is its two models, as the downloader names them", func(t *testing.T) {
		base := t.TempDir()
		repo := filepath.Join(base, "llamacpp", "unsloth", "gemma-GGUF")
		makeFile(t, filepath.Join(repo, "gemma-Q4_0.gguf"), 1)
		makeFile(t, filepath.Join(repo, "mmproj-F16.gguf"), 1)
		writeText(t, filepath.Join(repo, recordName), recordYAML("x", "user", []string{"gemma-Q4_0.gguf", "mmproj-F16.gguf"}))
		assert.Equal(t, []string{"llamacpp:unsloth/gemma-GGUF/gemma-Q4_0", "llamacpp:unsloth/gemma-GGUF/gemma-Q4_0-multimodal"}, keys(scan(t, base)))
	})
}

func TestList(t *testing.T) {
	t.Run("a curated GGUF on disk merges into its entry", func(t *testing.T) {
		base := t.TempDir()
		assert.False(t, listing(t, base, "ventunoq", sampleCatalog)[gemmaID].installed)

		installGemma(t, base, "")
		listed := listing(t, base, "ventunoq", sampleCatalog)
		gemma := listed[gemmaID]
		require.NotNil(t, gemma)
		assert.Len(t, listed, 2)
		assert.True(t, gemma.curated)
		assert.True(t, gemma.installed)
		assert.False(t, gemma.downloading)
		assert.Nil(t, gemma.record, "a legacy install: no record")
		assert.Equal(t, "google", gemma.publisher, "the declaration's publisher")
		assert.Equal(t, "llamacpp", gemma.runtime)
	})

	t.Run("the record of a curated GGUF comes along", func(t *testing.T) {
		base := t.TempDir()
		installGemma(t, base, gemmaRecord)
		gemma := listing(t, base, "ventunoq", sampleCatalog)[gemmaID]
		require.NotNil(t, gemma.record)
		assert.Equal(t, gemmaID, gemma.record.modelID)
		assert.Equal(t, "llamacpp", gemma.record.inputs["models_repository"])
	})

	t.Run("a corrupt record is ignored", func(t *testing.T) {
		base := t.TempDir()
		installGemma(t, base, "a: b: c\n")
		gemma := listing(t, base, "ventunoq", sampleCatalog)[gemmaID]
		assert.True(t, gemma.installed)
		assert.Nil(t, gemma.record)
	})

	t.Run("an undeclared download is a user model, and leaves the curated one alone", func(t *testing.T) {
		base := t.TempDir()
		repo := filepath.Join(base, "llamacpp", "TheBloke", "Mistral-7B-Instruct-v0.2-GGUF")
		makeFile(t, filepath.Join(repo, "mistral.Q4_0.gguf"), 1)
		writeText(t, filepath.Join(repo, recordName), recordYAML("llamacpp:mistral.Q4_0", "user", []string{"mistral.Q4_0.gguf"}))
		listed := listing(t, base, "ventunoq", sampleCatalog)
		e := listed["llamacpp:TheBloke/Mistral-7B-Instruct-v0.2-GGUF/mistral.Q4_0"]
		require.NotNil(t, e)
		assert.True(t, e.installed)
		assert.False(t, e.curated)
		assert.False(t, listed[gemmaID].installed)
	})

	t.Run("a file named like a curated model, from another repository, is not that model", func(t *testing.T) {
		base := t.TempDir()
		makeFile(t, filepath.Join(base, "llamacpp", "bartowski", "gemma-clone-GGUF", "gemma-4-E2B_q4_0-it.gguf"), 1)
		listed := listing(t, base, "ventunoq", sampleCatalog)
		assert.False(t, listed[gemmaID].installed)
		clone := listed["llamacpp:bartowski/gemma-clone-GGUF/gemma-4-E2B_q4_0-it"]
		require.NotNil(t, clone, "qualified by location")
		assert.True(t, clone.installed)
		assert.False(t, clone.curated)

		installGemma(t, base, "")
		listed = listing(t, base, "ventunoq", sampleCatalog)
		assert.True(t, listed[gemmaID].installed)
		assert.NotNil(t, listed["llamacpp:bartowski/gemma-clone-GGUF/gemma-4-E2B_q4_0-it"])
	})

	t.Run("a pending curated download merges by location", func(t *testing.T) {
		base := t.TempDir()
		writeText(t, filepath.Join(base, gemmaRepo, markerName),
			`{"model_url":"https://huggingface.co/google/gemma-4-E2B-it-qat-q4_0-gguf/blob/main/gemma-4-E2B_q4_0-it.gguf"}`)
		listed := listing(t, base, "ventunoq", sampleCatalog)
		assert.Len(t, listed, 2)
		assert.True(t, listed[gemmaID].downloading)
		assert.True(t, listed[gemmaID].curated)
	})

	t.Run("an ad-hoc install a later catalog declares becomes the curated model", func(t *testing.T) {
		base := t.TempDir()
		repo := filepath.Join(base, "llamacpp", "unsloth", "SmolLM2-135M-Instruct-GGUF")
		makeFile(t, filepath.Join(repo, "SmolLM2-135M-Instruct-Q4_K_M.gguf"), 1)
		writeText(t, filepath.Join(repo, recordName), recordYAML(
			"llamacpp:unsloth/SmolLM2-135M-Instruct-GGUF/SmolLM2-135M-Instruct-Q4_K_M", "user",
			[]string{"SmolLM2-135M-Instruct-Q4_K_M.gguf"}, "model_url: llamacpp:unsloth/SmolLM2-135M-Instruct-GGUF:Q4_K_M"))
		assert.Contains(t, listing(t, base, "ventunoq", sampleCatalog), "llamacpp:unsloth/SmolLM2-135M-Instruct-GGUF/SmolLM2-135M-Instruct-Q4_K_M")

		promoted := sampleCatalog + ` - "llamacpp:SmolLM2-135M-Instruct-Q4_K_M":
    name: "SmolLM2 135M"
    deployment:
      handler: "hf-handler"
      platforms:
        - ventunoq:
            variables:
              model_url: "https://huggingface.co/unsloth/SmolLM2-135M-Instruct-GGUF/blob/pinned0sha/SmolLM2-135M-Instruct-Q4_K_M.gguf"
              models_repository: "llamacpp"
              model_directory: "unsloth/SmolLM2-135M-Instruct-GGUF"
`
		listed := listing(t, base, "ventunoq", promoted)
		assert.NotContains(t, listed, "llamacpp:unsloth/SmolLM2-135M-Instruct-GGUF/SmolLM2-135M-Instruct-Q4_K_M")
		e := listed["llamacpp:SmolLM2-135M-Instruct-Q4_K_M"]
		require.NotNil(t, e)
		assert.True(t, e.curated)
		assert.True(t, e.installed)
		require.NotNil(t, e.record, "the record matched by location comes along")
	})

	t.Run("runtime and publisher per handler", func(t *testing.T) {
		listed := listing(t, t.TempDir(), "ventunoq", sampleCatalog+` - "ei:aihub-based":
    deployment:
      handler: "ei-handler"
      platforms:
        - ventunoq:
            variables: {models_repository: "edge-impulse", model_name: "aihub-based.eim"}
    metadata:
      model_publisher: "qualcomm-ai-hub"
 - "genie:qwen":
    deployment:
      handler: "ai-hub-handler"
      platforms:
        - ventunoq:
            variables: {model_type: "genie", model_name: "qwen", models_repository: "genai"}
 - "pose-estimation":
    deployment: {handler: "ai-hub-handler", pre-loaded: true}
 - "face-detection":
    deployment: {handler: "ei-handler", pre-loaded: true}
 - "no-deployment":
    name: "skipped"
`)
		got := map[string][2]string{}
		for id, e := range listed {
			got[id] = [2]string{e.runtime, e.publisher}
		}
		assert.Equal(t, map[string][2]string{
			gemmaID:           {"llamacpp", "google"},
			"ei:other-model":  {"edge-impulse-sdk", "edge-impulse"},
			"ei:aihub-based":  {"edge-impulse-sdk", "qualcomm-ai-hub"},
			"genie:qwen":      {"qnn", "qualcomm-ai-hub"},
			"pose-estimation": {"qnn", "qualcomm-ai-hub"},
			"face-detection":  {"edge-impulse-sdk", "edge-impulse"},
		}, got)
		assert.True(t, listed["pose-estimation"].installed)
	})

	t.Run("the curated record is the entry's own, never a sibling's", func(t *testing.T) {
		base := t.TempDir()
		repo := filepath.Join(base, "edge-impulse", "shared")
		makeFile(t, filepath.Join(repo, "m.eim"), 1)
		writeText(t, filepath.Join(repo, recordName), `models:
- {handler: ei-handler, model_id: "ei:a", files: [a.eim]}
- {handler: ei-handler, model_id: "ei:b", files: [b.eim]}
`)
		cat := `models:
 - "ei:b":
    deployment:
      handler: "ei-handler"
      platforms: [{ventunoq: {variables: {models_repository: "edge-impulse", model_directory: "shared"}}}]
 - "ei:c":
    deployment:
      handler: "ei-handler"
      platforms: [{ventunoq: {variables: {models_repository: "edge-impulse", model_directory: "shared"}}}]
`
		listed := listing(t, base, "ventunoq", cat)
		require.NotNil(t, listed["ei:b"].record)
		assert.Equal(t, "ei:b", listed["ei:b"].record.modelID)
		assert.Nil(t, listed["ei:c"].record)
	})

	t.Run("the record of a fuzzy-matched folder", func(t *testing.T) {
		base := t.TempDir()
		matched := filepath.Join(base, "qwen_genie_w4a16_proxy")
		makeFile(t, filepath.Join(matched, "weights.bin"), 1)
		writeText(t, filepath.Join(matched, recordName), "models:\n- model_id: genie:fuzzy\n")
		listed := listing(t, base, "", `models:
 - "genie:fuzzy":
    deployment:
      handler: "ai-hub-handler"
      platforms: [{ventunoq: {variables: {model_directory: "qwen-genie-w4a16"}}}]
`)
		assert.True(t, listed["genie:fuzzy"].installed)
		require.NotNil(t, listed["genie:fuzzy"].record)
	})
}

const multiBoardCatalog = `models:
 - "llamacpp:multi-Q4_0":
    deployment:
      handler: "hf-handler"
      platforms:
        - ventunoq:
            variables:
              model_url: "https://huggingface.co/org/multi-gguf/blob/ventunosha/multi-Q4_0.gguf"
              models_repository: "llamacpp"
              model_directory: "org/multi-gguf"
        - unoq:
            variables:
              model_url: "https://huggingface.co/unoorg/multi-gguf/blob/unosha/multi-Q4_0.gguf"
              models_repository: "llamacpp"
              model_directory: "org/multi-gguf"
`

func TestMultiPlatformEntry(t *testing.T) {
	base := t.TempDir()
	assert.Equal(t, []string{"llamacpp:multi-Q4_0"}, keys(listing(t, base, "ventunoq", multiBoardCatalog)))

	makeFile(t, filepath.Join(base, "llamacpp", "org", "multi-gguf", "multi-Q4_0.gguf"), 1)
	listed := listing(t, base, "ventunoq", multiBoardCatalog)
	assert.Len(t, listed, 1)
	assert.True(t, listed["llamacpp:multi-Q4_0"].installed)

	// The board's own platform drives what is read, the first one otherwise.
	assert.Equal(t, "unoorg", listing(t, base, "unoq", multiBoardCatalog)["llamacpp:multi-Q4_0"].publisher)
	assert.Equal(t, "org", listing(t, base, "other", multiBoardCatalog)["llamacpp:multi-Q4_0"].publisher)
}

// The text and the multimodal model of one GGUF, declared as two entries on the same file.
const (
	e4bDir          = "google/gemma-4-E4B-it-qat-q4_0-gguf"
	e4bText         = "gemma-4-E4B_q4_0-it.gguf"
	e4bMmproj       = "gemma-4-E4B-it-mmproj.gguf"
	e4bTextID       = "llamacpp:gemma-4-E4B_q4_0-it"
	e4bMultimodalID = "llamacpp:gemma-4-E4B_q4_0-it-multimodal"
)

var e4bCatalog = fmt.Sprintf(`models:
 - "%[1]s":
    deployment:
      handler: "hf-handler"
      platforms:
        - ventunoq:
            variables:
              model_url: "https://huggingface.co/%[3]s/blob/e998672c/%[4]s"
              models_repository: "llamacpp"
              model_directory: "%[3]s"
 - "%[2]s":
    deployment:
      handler: "hf-handler"
      platforms:
        - ventunoq:
            variables:
              model_url: "https://huggingface.co/%[3]s/blob/e998672c/%[4]s"
              model_mmproj_url: "https://huggingface.co/%[3]s/blob/4b4a2c1d/%[5]s"
              models_repository: "llamacpp"
              model_directory: "%[3]s"
`, e4bTextID, e4bMultimodalID, e4bDir, e4bText, e4bMmproj)

var (
	e4bTextRecord       = fmt.Sprintf("- {handler: hf-handler, model_id: %q, model_origin: built_in, files: [%s]}\n", e4bTextID, e4bText)
	e4bMultimodalRecord = fmt.Sprintf("- {handler: hf-handler, model_id: %q, model_origin: built_in, files: [%s, %s]}\n", e4bMultimodalID, e4bMmproj, e4bText)
)

func e4bListing(t *testing.T, files []string, records []string, markerPatterns ...string) map[string]*listedModel {
	t.Helper()
	base := t.TempDir()
	repo := filepath.Join(base, "llamacpp", filepath.FromSlash(e4bDir))
	require.NoError(t, os.MkdirAll(repo, 0o755))
	for _, f := range files {
		makeFile(t, filepath.Join(repo, f), 1024*1024)
	}
	if len(records) > 0 {
		writeText(t, filepath.Join(repo, recordName), "models:\n"+strings.Join(records, ""))
	}
	if len(markerPatterns) > 0 {
		writeText(t, filepath.Join(repo, markerName), fmt.Sprintf(`{"model_url":"https://huggingface.co/%s/blob/e998672c/%s","file_patterns":["%s"]}`,
			e4bDir, e4bText, strings.Join(markerPatterns, `","`)))
	}
	listed := listing(t, base, "ventunoq", e4bCatalog)
	require.Equal(t, []string{e4bTextID, e4bMultimodalID}, keys(listed))
	return listed
}

func TestTextAndMultimodalModels(t *testing.T) {
	t.Run("the text model alone does not install the multimodal one", func(t *testing.T) {
		listed := e4bListing(t, []string{e4bText}, []string{e4bTextRecord})
		assert.True(t, listed[e4bTextID].installed)
		assert.False(t, listed[e4bMultimodalID].installed)
	})

	t.Run("both installed, each with its own record", func(t *testing.T) {
		listed := e4bListing(t, []string{e4bText, e4bMmproj}, []string{e4bTextRecord, e4bMultimodalRecord})
		text, mm := listed[e4bTextID], listed[e4bMultimodalID]
		assert.True(t, text.installed)
		assert.True(t, mm.installed)
		assert.Empty(t, text.mmproj)
		assert.True(t, strings.HasSuffix(mm.mmproj, e4bMmproj))
		assert.Equal(t, 1.0, *text.diskSizeMB)
		assert.Equal(t, 2.0, *mm.diskSizeMB)
		assert.Equal(t, e4bTextID, text.record.modelID)
		assert.Equal(t, e4bMultimodalID, mm.record.modelID)
	})

	t.Run("a projector fetched over the text model leaves it installed", func(t *testing.T) {
		listed := e4bListing(t, []string{e4bText}, []string{e4bTextRecord}, e4bMmproj)
		assert.True(t, listed[e4bTextID].installed)
		assert.False(t, listed[e4bTextID].downloading)
		assert.False(t, listed[e4bMultimodalID].installed)
		assert.True(t, listed[e4bMultimodalID].downloading)
	})

	t.Run("a fresh multimodal download reads as the multimodal model downloading", func(t *testing.T) {
		listed := e4bListing(t, nil, nil, e4bText, e4bMmproj)
		assert.True(t, listed[e4bMultimodalID].downloading)
		assert.False(t, listed[e4bTextID].installed)
	})

	t.Run("the text model deleted while the multimodal stays is not installed", func(t *testing.T) {
		listed := e4bListing(t, []string{e4bText, e4bMmproj}, []string{e4bMultimodalRecord})
		text, mm := listed[e4bTextID], listed[e4bMultimodalID]
		assert.False(t, text.installed)
		assert.Nil(t, text.diskSizeMB)
		assert.Nil(t, text.record)
		assert.True(t, mm.installed)
		assert.Equal(t, e4bMultimodalID, mm.record.modelID)
	})

	t.Run("a projector next to the text model does not install the multimodal one", func(t *testing.T) {
		listed := e4bListing(t, []string{e4bText, e4bMmproj}, []string{e4bTextRecord})
		assert.True(t, listed[e4bTextID].installed)
		assert.False(t, listed[e4bMultimodalID].installed)
		assert.Nil(t, listed[e4bMultimodalID].record)
	})

	t.Run("a record from before the split installs both", func(t *testing.T) {
		old := fmt.Sprintf("- {handler: hf-handler, model_id: %q, files: [%s, %s]}\n", e4bTextID, e4bText, e4bMmproj)
		listed := e4bListing(t, []string{e4bText, e4bMmproj}, []string{old})
		assert.True(t, listed[e4bTextID].installed)
		assert.Equal(t, e4bTextID, listed[e4bTextID].record.modelID)
		assert.True(t, listed[e4bMultimodalID].installed)
	})

	t.Run("a GGUF without records is installed by its files", func(t *testing.T) {
		listed := e4bListing(t, []string{e4bText, e4bMmproj}, nil)
		assert.True(t, listed[e4bTextID].installed)
		assert.True(t, listed[e4bMultimodalID].installed)
	})
}
