package hcl

import (
	"os"
	"path/filepath"
	"testing"

	hclbase "github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/hoopoelabs/hoptag/internal/models"
	"github.com/hoopoelabs/hoptag/internal/providers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriterInPlace(t *testing.T) {
	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "main.tf")
	err := os.WriteFile(filePath, []byte("resource \"aws_instance\" \"a\" {}\n"), 0644)
	require.NoError(t, err)

	file, diags := hclwrite.ParseConfig([]byte("resource \"aws_instance\" \"a\" {\n  tags = {\n    Env = \"prod\"\n  }\n}\n"), "main.tf", hclbase.Pos{Line: 1, Column: 1})
	require.False(t, diags.HasErrors())

	w := NewWriter(models.ModeInPlace)
	err = w.WriteFile(filePath, file)
	require.NoError(t, err)

	content, err := os.ReadFile(filePath)
	require.NoError(t, err)
	assert.Contains(t, string(content), "Env = \"prod\"")
}

func TestWriterRename(t *testing.T) {
	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "main.tf")
	err := os.WriteFile(filePath, []byte("resource \"aws_instance\" \"a\" {}\n"), 0644)
	require.NoError(t, err)

	file, diags := hclwrite.ParseConfig([]byte("resource \"aws_instance\" \"a\" {\n  tags = {\n    Env = \"prod\"\n  }\n}\n"), "main.tf", hclbase.Pos{Line: 1, Column: 1})
	require.False(t, diags.HasErrors())

	w := NewWriter(models.ModeRename)
	err = w.WriteFile(filePath, file)
	require.NoError(t, err)

	// Original should be backed up as main.tf.bak
	bakContent, err := os.ReadFile(filePath + ".bak")
	require.NoError(t, err)
	assert.Equal(t, "resource \"aws_instance\" \"a\" {}\n", string(bakContent))

	// main.hoptag.tf should have modified content
	hoptagContent, err := os.ReadFile(filepath.Join(tmpDir, "main.hoptag.tf"))
	require.NoError(t, err)
	assert.Contains(t, string(hoptagContent), "Env = \"prod\"")
}

func TestWriteOverrideFile(t *testing.T) {
	tmpDir := t.TempDir()
	src := `
resource "aws_instance" "web" {
  ami = "ami-123"
}
resource "azurerm_resource_group" "rg" {
  name = "rg1"
}
`
	file, diags := hclwrite.ParseConfig([]byte(src), "main.tf", hclbase.Pos{Line: 1, Column: 1})
	require.False(t, diags.HasErrors())

	opts := models.ApplyOptions{
		Tags: models.TagMap{
			"Environment": "production",
			"ManagedBy":   "hoptag",
		},
	}
	reg := providers.DefaultRegistry()

	outPath, count, err := WriteOverrideFile(tmpDir, ".tf", []*hclwrite.File{file}, opts, reg)
	require.NoError(t, err)
	assert.Equal(t, 2, count)
	assert.Equal(t, filepath.Join(tmpDir, "_hoptag_override.tf"), outPath)

	hopPath, hopCount, err := WriteOverrideFile(tmpDir, ".hop", []*hclwrite.File{file}, opts, reg)
	require.NoError(t, err)
	assert.Equal(t, 2, hopCount)
	assert.Equal(t, filepath.Join(tmpDir, "_hoptag_override.hop"), hopPath)

	content, err := os.ReadFile(outPath)
	require.NoError(t, err)
	outStr := string(content)

	assert.Contains(t, outStr, "Generated automatically by hoptag")
	assert.Contains(t, outStr, `resource "aws_instance" "web"`)
	assert.Contains(t, outStr, `resource "azurerm_resource_group" "rg"`)
	assert.Contains(t, outStr, `Environment = "production"`)
	assert.Contains(t, outStr, `ManagedBy   = "hoptag"`)
}

func TestWriteOverrideFileMergesExistingTags(t *testing.T) {
	tmpDir := t.TempDir()
	src := `
resource "aws_instance" "named" {
  tags = {
    Name        = "web"
    Environment = "dev"
  }
}

resource "aws_instance" "dynamic" {
  tags = var.common_tags
}

resource "google_compute_instance" "vm" {
  labels = var.gcp_labels
}
`
	file, diags := hclwrite.ParseConfig([]byte(src), "main.tf", hclbase.Pos{Line: 1, Column: 1})
	require.False(t, diags.HasErrors())

	opts := models.ApplyOptions{
		Tags: models.TagMap{
			"Environment": "production",
			"ManagedBy":   "hoptag",
		},
	}

	outPath, count, err := WriteOverrideFile(tmpDir, ".tf", []*hclwrite.File{file}, opts, providers.DefaultRegistry())
	require.NoError(t, err)
	assert.Equal(t, 3, count)

	content, err := os.ReadFile(outPath)
	require.NoError(t, err)
	outStr := string(content)

	assert.Regexp(t, `Name\s+=\s+"web"`, outStr)
	assert.Regexp(t, `Environment\s+=\s+"production"`, outStr)
	assert.NotContains(t, outStr, `"dev"`)
	assert.Contains(t, outStr, "tags = merge(var.common_tags, {")
	assert.Contains(t, outStr, "labels = merge(var.gcp_labels, {")
	assert.Contains(t, outStr, `ManagedBy   = "hoptag"`)
}

func TestWriteOverrideFilePreserveExisting(t *testing.T) {
	tmpDir := t.TempDir()
	src := `
resource "aws_instance" "named" {
  tags = {
    Environment = "dev"
  }
}

resource "aws_instance" "dynamic" {
  tags = var.common_tags
}
`
	file, diags := hclwrite.ParseConfig([]byte(src), "main.tf", hclbase.Pos{Line: 1, Column: 1})
	require.False(t, diags.HasErrors())

	opts := models.ApplyOptions{
		Tags: models.TagMap{
			"Environment": "production",
			"ManagedBy":   "hoptag",
		},
		PreserveExisting: true,
	}

	outPath, _, err := WriteOverrideFile(tmpDir, ".tf", []*hclwrite.File{file}, opts, providers.DefaultRegistry())
	require.NoError(t, err)

	content, err := os.ReadFile(outPath)
	require.NoError(t, err)
	outStr := string(content)

	assert.Contains(t, outStr, `Environment = "dev"`)
	assert.Regexp(t, `resource "aws_instance" "named" \{\n  tags = \{\n    Environment = "dev"\n    ManagedBy   = "hoptag"\n  \}`, outStr)
	assert.Contains(t, outStr, "tags = merge({")
	assert.Contains(t, outStr, "}, var.common_tags)")
}

func TestWriteOverrideFileDryRunAndStaleCleanup(t *testing.T) {
	tmpDir := t.TempDir()
	stale := filepath.Join(tmpDir, OverrideFileName)
	require.NoError(t, os.WriteFile(stale, []byte("stale\n"), 0644))

	src := `resource "aws_route" "r" { route_table_id = "rtb-1" }`
	file, diags := hclwrite.ParseConfig([]byte(src), "main.tf", hclbase.Pos{Line: 1, Column: 1})
	require.False(t, diags.HasErrors())

	opts := models.ApplyOptions{
		Tags:   models.TagMap{"Environment": "production"},
		DryRun: true,
	}
	_, count, err := WriteOverrideFile(tmpDir, ".tf", []*hclwrite.File{file}, opts, providers.DefaultRegistry())
	require.NoError(t, err)
	assert.Equal(t, 0, count)
	_, statErr := os.Stat(stale)
	assert.NoError(t, statErr, "dry-run must not delete an existing override file")

	opts.DryRun = false
	_, count, err = WriteOverrideFile(tmpDir, ".tf", []*hclwrite.File{file}, opts, providers.DefaultRegistry())
	require.NoError(t, err)
	assert.Equal(t, 0, count)
	_, statErr = os.Stat(stale)
	assert.True(t, os.IsNotExist(statErr))
}
