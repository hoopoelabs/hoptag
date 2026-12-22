package hcl

import (
	"fmt"
	"sort"
	"strings"

	hclbase "github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/hoopoelabs/hoptag/internal/models"
	"github.com/hoopoelabs/hoptag/internal/providers"
	"github.com/zclconf/go-cty/cty"
)

// InjectTags processes an HCL file's AST, tagging all eligible resource blocks.
func InjectTags(
	file *hclwrite.File,
	filePath string,
	opts models.ApplyOptions,
	registry *providers.Registry,
) (*models.FileApplyResult, error) {
	result := &models.FileApplyResult{
		FilePath: filePath,
		Stats:    make([]models.ResourceTagStats, 0),
	}

	body := file.Body()
	blocks := body.Blocks()

	for _, block := range blocks {
		if block.Type() != "resource" {
			continue
		}

		labels := block.Labels()
		if len(labels) < 2 {
			continue
		}
		resourceType := labels[0]
		resourceName := labels[1]

		// Check filter regex
		if opts.FilterRegex != nil && !opts.FilterRegex.MatchString(resourceType) {
			continue
		}

		// Check skip regex
		if opts.SkipRegex != nil && opts.SkipRegex.MatchString(resourceType) {
			continue
		}

		// Detect provider
		provider, found := registry.Detect(resourceType)
		if !found || !provider.CanTag(resourceType) {
			continue
		}

		attrName := provider.TagAttributeName(resourceType)
		resBody := block.Body()
		attr := resBody.GetAttribute(attrName)

		stats := models.ResourceTagStats{
			ResourceType:  resourceType,
			ResourceName:  resourceName,
			AttributeName: attrName,
		}

		if attr == nil {
			// Case 1: Attribute does not exist. Create new map attribute.
			ctyMap := make(map[string]cty.Value, len(opts.Tags))
			for k, v := range opts.Tags {
				ctyMap[k] = cty.StringVal(v)
			}
			resBody.SetAttributeValue(attrName, cty.ObjectVal(ctyMap))

			stats.ExistingTags = 0
			stats.InjectedTags = len(opts.Tags)
			stats.UpdatedTags = 0
			result.ResourcesTagged++
			result.Modified = true
		} else {
			// Case 2: Attribute already exists.
			exprTokens := attr.Expr().BuildTokens(nil)
			exprBytes := exprTokens.Bytes()

			parsedExpr, diags := hclsyntax.ParseExpression(exprBytes, "expr.tf", hclbase.Pos{Line: 1, Column: 1})
			if diags.HasErrors() {
				// If unparseable by hclsyntax, fallback to wrapping with merge()
				newTokens := wrapWithMerge(exprTokens, opts.Tags, opts.PreserveExisting)
				resBody.SetAttributeRaw(attrName, newTokens)
				stats.DynamicWrapped = true
				result.ResourcesTagged++
				result.Modified = true
			} else if _, isObj := parsedExpr.(*hclsyntax.ObjectConsExpr); isObj {
				// Subcase 2A: Map / Object literal { ... }
				mergedTokens, existingCount, injectedCount, updatedCount, err := mergeObjectLiteralTokens(
					exprBytes,
					opts.Tags,
					opts.PreserveExisting,
				)
				if err != nil {
					// Fallback to merge() wrapper if token merging hits syntax edge case
					newTokens := wrapWithMerge(exprTokens, opts.Tags, opts.PreserveExisting)
					resBody.SetAttributeRaw(attrName, newTokens)
					stats.DynamicWrapped = true
				} else {
					resBody.SetAttributeRaw(attrName, mergedTokens)
					stats.ExistingTags = existingCount
					stats.InjectedTags = injectedCount
					stats.UpdatedTags = updatedCount
				}
				result.ResourcesTagged++
				result.Modified = true
			} else {
				// Subcase 2B/2C: Dynamic expression (variable, function call, traversal)
				newTokens := wrapWithMerge(exprTokens, opts.Tags, opts.PreserveExisting)
				resBody.SetAttributeRaw(attrName, newTokens)
				stats.DynamicWrapped = true
				result.ResourcesTagged++
				result.Modified = true
			}
		}

		result.Stats = append(result.Stats, stats)
	}

	return result, nil
}

// mergedTagExpr returns the tag/label expression that should be written into an
// override file. Terraform override files replace an attribute entirely, so the
// expression must already include existing keys and any dynamic source expression.
func mergedTagExpr(body *hclwrite.Body, attrName string, tags models.TagMap, preserveExisting bool) hclwrite.Tokens {
	attr := body.GetAttribute(attrName)
	if attr == nil {
		return BuildObjectTokens(tags)
	}

	exprTokens := attr.Expr().BuildTokens(nil)
	exprBytes := exprTokens.Bytes()
	parsedExpr, diags := hclsyntax.ParseExpression(exprBytes, "expr.tf", hclbase.Pos{Line: 1, Column: 1})
	if !diags.HasErrors() {
		if _, isObj := parsedExpr.(*hclsyntax.ObjectConsExpr); isObj {
			if merged, _, _, _, err := mergeObjectLiteralTokens(exprBytes, tags, preserveExisting); err == nil {
				return merged
			}
		}
	}
	return wrapWithMerge(exprTokens, tags, preserveExisting)
}

// BuildObjectTokens constructs an hclwrite.Tokens slice representing a formatted map literal.
func BuildObjectTokens(tags models.TagMap) hclwrite.Tokens {
	f := hclwrite.NewEmptyFile()
	ctyMap := make(map[string]cty.Value, len(tags))
	for k, v := range tags {
		ctyMap[k] = cty.StringVal(v)
	}
	f.Body().SetAttributeValue("dummy", cty.ObjectVal(ctyMap))
	dummyAttr := f.Body().GetAttribute("dummy")
	if dummyAttr == nil {
		return nil
	}
	return dummyAttr.Expr().BuildTokens(nil)
}

// wrapWithMerge wraps an expression with merge(..., { ... }) adhering to preserveExisting.
func wrapWithMerge(existingTokens hclwrite.Tokens, tags models.TagMap, preserveExisting bool) hclwrite.Tokens {
	injectedTokens := BuildObjectTokens(tags)
	cleanExisting := trimTokenWhitespace(existingTokens)

	if preserveExisting {
		// Existing tags override injected: merge(injected, existing)
		return hclwrite.TokensForFunctionCall("merge", injectedTokens, cleanExisting)
	}
	// Injected tags override existing: merge(existing, injected)
	return hclwrite.TokensForFunctionCall("merge", cleanExisting, injectedTokens)
}

// mergeObjectLiteralTokens merges tags into an object literal by editing the
// source at the parsed item positions, so comments, layout, nested objects, and
// every HCL item separator (newline, comma, "=" or ":") are preserved.
func mergeObjectLiteralTokens(
	rawBytes []byte,
	incomingTags models.TagMap,
	preserveExisting bool,
) (hclwrite.Tokens, int, int, int, error) {
	parsedExpr, diags := hclsyntax.ParseExpression(rawBytes, "expr.tf", hclbase.Pos{Line: 1, Column: 1})
	if diags.HasErrors() {
		return nil, 0, 0, 0, fmt.Errorf("failed to parse object literal: %s", diags.Error())
	}

	obj, ok := parsedExpr.(*hclsyntax.ObjectConsExpr)
	if !ok {
		return nil, 0, 0, 0, fmt.Errorf("expression is not an object literal")
	}

	type edit struct {
		start, end int
		text       string
	}
	var edits []edit

	existingKeys := make(map[string]bool)
	updatedCount := 0
	for _, item := range obj.Items {
		keyRange := item.KeyExpr.Range()
		k := cleanKeyName(string(rawBytes[keyRange.Start.Byte:keyRange.End.Byte]))
		existingKeys[k] = true

		newVal, hasIncoming := incomingTags[k]
		if !hasIncoming || preserveExisting {
			continue
		}
		valRange := item.ValueExpr.Range()
		edits = append(edits, edit{start: valRange.Start.Byte, end: valRange.End.Byte, text: quoteHCLString(newVal)})
		updatedCount++
	}

	keysToAdd := make([]string, 0)
	for k := range incomingTags {
		if !existingKeys[k] {
			keysToAdd = append(keysToAdd, k)
		}
	}
	sort.Strings(keysToAdd)

	if len(keysToAdd) > 0 {
		openIdx := obj.SrcRange.Start.Byte
		closeIdx := obj.SrcRange.End.Byte - 1
		if closeIdx <= openIdx || rawBytes[openIdx] != '{' || rawBytes[closeIdx] != '}' {
			return nil, 0, 0, 0, fmt.Errorf("could not locate object braces")
		}

		items := make([]string, len(keysToAdd))
		for i, k := range keysToAdd {
			items[i] = formatKeyIdent(k) + " = " + quoteHCLString(incomingTags[k])
		}

		beforeClose := strings.TrimRight(string(rawBytes[:closeIdx]), " \t")
		pos := len(beforeClose)
		last := beforeClose[len(beforeClose)-1]

		var text string
		switch {
		case !strings.Contains(string(rawBytes[openIdx:closeIdx]), "\n"):
			// Single-line object: continue the same line with comma separators.
			joined := strings.Join(items, ", ")
			switch last {
			case '{':
				text = " " + joined + " "
			case ',':
				text = " " + joined + " "
			default:
				text = ", " + joined + " "
			}
		case last == '\n':
			// Closing brace on its own line: add new lines just above it.
			text = strings.Join(items, "\n") + "\n"
		default:
			// Closing brace trails the last item: break onto new lines.
			text = "\n" + strings.Join(items, "\n") + "\n"
		}
		edits = append(edits, edit{start: pos, end: pos, text: text})
	}

	sort.SliceStable(edits, func(i, j int) bool { return edits[i].start > edits[j].start })
	src := string(rawBytes)
	for _, e := range edits {
		src = src[:e.start] + e.text + src[e.end:]
	}

	f, parseDiags := hclwrite.ParseConfig([]byte("x = "+strings.TrimSpace(src)+"\n"), "merged.tf", hclbase.Pos{Line: 1, Column: 1})
	if parseDiags.HasErrors() {
		return nil, 0, 0, 0, fmt.Errorf("merged object literal is invalid: %s", parseDiags.Error())
	}
	attr := f.Body().GetAttribute("x")
	if attr == nil {
		return nil, 0, 0, 0, fmt.Errorf("merged object literal is missing")
	}

	return attr.Expr().BuildTokens(nil), len(existingKeys), len(keysToAdd), updatedCount, nil
}

func quoteHCLString(s string) string {
	return "\"" + escapeHCLString(s) + "\""
}

func cleanKeyName(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 2 {
		if (raw[0] == '"' && raw[len(raw)-1] == '"') || (raw[0] == '\'' && raw[len(raw)-1] == '\'') {
			return raw[1 : len(raw)-1]
		}
	}
	return raw
}

func formatKeyIdent(k string) string {
	needsQuote := false
	for _, ch := range k {
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_') {
			needsQuote = true
			break
		}
	}
	if needsQuote {
		return fmt.Sprintf("%q", k)
	}
	return k
}

// escapeHCLString escapes a value for an HCL quoted string so "${" and "%{"
// stay literal text instead of becoming template interpolation.
func escapeHCLString(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "\"", "\\\"")
	s = strings.ReplaceAll(s, "\n", "\\n")
	s = strings.ReplaceAll(s, "\r", "\\r")
	s = strings.ReplaceAll(s, "\t", "\\t")
	s = strings.ReplaceAll(s, "${", "$${")
	s = strings.ReplaceAll(s, "%{", "%%{")
	return s
}

func trimTokenWhitespace(toks hclwrite.Tokens) hclwrite.Tokens {
	start := 0
	for start < len(toks) && (toks[start].Type == hclsyntax.TokenNewline) {
		start++
	}
	end := len(toks)
	for end > start && (toks[end-1].Type == hclsyntax.TokenNewline) {
		end--
	}
	return toks[start:end]
}
