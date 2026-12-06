package main

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// withoutPluginAPIs removes procedures and tags for the given fully qualified
// service names, then prunes schemas referenced only by the removed procedures.
func withoutPluginAPIs(data []byte, names map[string]bool) ([]byte, error) {
	if len(names) == 0 {
		return data, nil
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("decode OpenAPI YAML: %w", err)
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("decode OpenAPI YAML: expected a mapping")
	}
	root := doc.Content[0]

	var removed []*yaml.Node
	if paths := openAPIField(root, "paths"); paths != nil && paths.Kind == yaml.MappingNode {
		removeOpenAPIFields(paths, func(path string, item *yaml.Node) bool {
			path, absolute := strings.CutPrefix(path, "/")
			service, _, procedure := strings.Cut(path, "/")
			if !absolute || !procedure || !names[service] {
				return false
			}
			removed = append(removed, item)
			return true
		})
	}

	var tagsChanged bool
	if tags := openAPIField(root, "tags"); tags != nil && tags.Kind == yaml.SequenceNode {
		count := len(tags.Content)
		tags.Content = slices.DeleteFunc(tags.Content, func(tag *yaml.Node) bool {
			name := openAPIField(tag, "name")
			return name != nil && names[name.Value]
		})
		tagsChanged = len(tags.Content) != count
	}
	if len(removed) == 0 && !tagsChanged {
		return data, nil
	}
	if len(removed) != 0 {
		pruneOpenAPISchemas(root, removed)
	}

	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(&doc); err != nil {
		return nil, fmt.Errorf("encode OpenAPI YAML: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, fmt.Errorf("finish encoding OpenAPI YAML: %w", err)
	}
	return out.Bytes(), nil
}

func openAPIField(node *yaml.Node, name string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(node.Content); i += 2 {
		if node.Content[i].Value == name {
			return node.Content[i+1]
		}
	}
	return nil
}

func removeOpenAPIFields(node *yaml.Node, remove func(string, *yaml.Node) bool) {
	kept := node.Content[:0]
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if !remove(key.Value, value) {
			kept = append(kept, key, value)
		}
	}
	node.Content = kept
}

func pruneOpenAPISchemas(root *yaml.Node, removed []*yaml.Node) {
	schemas := openAPIField(openAPIField(root, "components"), "schemas")
	if schemas == nil || schemas.Kind != yaml.MappingNode {
		return
	}
	definitions := make(map[string]*yaml.Node, len(schemas.Content)/2)
	for i := 0; i < len(schemas.Content); i += 2 {
		definitions[schemas.Content[i].Value] = schemas.Content[i+1]
	}

	candidates := make(map[string]bool)
	for _, path := range removed {
		traceOpenAPISchemas(path, schemas, definitions, candidates)
	}
	if len(candidates) == 0 {
		return
	}

	// Trace the retained document outside components.schemas. Also treat every
	// non-candidate schema as a root so its dependencies remain intact.
	retained := make(map[string]bool)
	traceOpenAPISchemas(root, schemas, definitions, retained)
	for name, schema := range definitions {
		if !candidates[name] && !retained[name] {
			retained[name] = true
			traceOpenAPISchemas(schema, schemas, definitions, retained)
		}
	}
	removeOpenAPIFields(schemas, func(name string, _ *yaml.Node) bool {
		return candidates[name] && !retained[name]
	})
}

func traceOpenAPISchemas(node, schemas *yaml.Node, definitions map[string]*yaml.Node, seen map[string]bool) {
	if node == schemas {
		return
	}
	if node.Kind != yaml.MappingNode {
		for _, child := range node.Content {
			traceOpenAPISchemas(child, schemas, definitions, seen)
		}
		return
	}
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if key.Value == "$ref" {
			if ref, ok := strings.CutPrefix(value.Value, "#/components/schemas/"); ok {
				name, _, _ := strings.Cut(ref, "/")
				if schema := definitions[name]; schema != nil && !seen[name] {
					seen[name] = true
					traceOpenAPISchemas(schema, schemas, definitions, seen)
				}
			}
		}
		traceOpenAPISchemas(value, schemas, definitions, seen)
	}
}
