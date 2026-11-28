package rag

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"salesflow/internal/llm"
)

const (
	defaultVectorStorePath = "database/vectors.json"
	defaultCaseStudiesDir  = "data/case_studies"
)

type document struct {
	Source    string    `json:"source"`
	Content   string    `json:"content"`
	Embedding []float64 `json:"embedding"`
}

// FetchSimilarCaseStudy finds the most similar case study from the local vector store.
func FetchSimilarCaseStudy(ctx context.Context, client *llm.Client, description string) (string, error) {
	docs, err := loadOrBuildStore(ctx, client, defaultVectorStorePath, defaultCaseStudiesDir)
	if err != nil {
		return "", err
	}
	if len(docs) == 0 {
		return "", fmt.Errorf("no case studies found in %s", defaultCaseStudiesDir)
	}

	queryVec, err := client.EmbedText(ctx, description)
	if err != nil {
		return "", fmt.Errorf("embed query: %w", err)
	}

	bestIdx := 0
	bestScore := -1.0
	for i, d := range docs {
		score := cosineSimilarity(queryVec, d.Embedding)
		if score > bestScore {
			bestScore = score
			bestIdx = i
		}
	}
	return docs[bestIdx].Content, nil
}

func loadOrBuildStore(ctx context.Context, client *llm.Client, storePath, docsDir string) ([]document, error) {
	if data, err := os.ReadFile(storePath); err == nil && len(data) > 0 {
		var docs []document
		if err := json.Unmarshal(data, &docs); err == nil && len(docs) > 0 {
			return docs, nil
		}
	}

	entries, err := os.ReadDir(docsDir)
	if err != nil {
		return nil, fmt.Errorf("read case studies dir: %w", err)
	}

	var docs []document
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		fullPath := filepath.Join(docsDir, entry.Name())
		raw, err := os.ReadFile(fullPath)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", fullPath, err)
		}
		content := string(raw)
		vec, err := client.EmbedText(ctx, content)
		if err != nil {
			return nil, fmt.Errorf("embed %s: %w", fullPath, err)
		}
		docs = append(docs, document{
			Source:    fullPath,
			Content:   content,
			Embedding: vec,
		})
	}

	if err := os.MkdirAll(filepath.Dir(storePath), 0o755); err != nil {
		return nil, err
	}
	encoded, err := json.MarshalIndent(docs, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(storePath, encoded, 0o644); err != nil {
		return nil, err
	}
	return docs, nil
}

func cosineSimilarity(a, b []float64) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return -1
	}
	var dot, normA, normB float64
	for i := range a {
		dot += a[i] * b[i]
		normA += a[i] * a[i]
		normB += b[i] * b[i]
	}
	if normA == 0 || normB == 0 {
		return -1
	}
	return dot / (math.Sqrt(normA) * math.Sqrt(normB))
}
