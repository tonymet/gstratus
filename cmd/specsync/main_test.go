package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPruneAndScaffold(t *testing.T) {
	fullDoc := map[string]any{
		"kind":    "discovery#restDescription",
		"name":    "pubsub",
		"version": "v1",
		"baseUrl": "https://pubsub.googleapis.com/",
		"resources": map[string]any{
			"projects": map[string]any{
				"resources": map[string]any{
					"topics": map[string]any{
						"methods": map[string]any{
							"list": map[string]any{
								"id":          "pubsub.projects.topics.list",
								"path":        "v1/{+project}/topics",
								"httpMethod":  "GET",
								"description": "Huge doc string that should be pruned away",
								"parameters": map[string]any{
									"project": map[string]any{"type": "string", "location": "path", "required": true},
								},
							},
							"unused": map[string]any{
								"id":         "pubsub.projects.topics.unused",
								"path":       "v1/{+project}/unused",
								"httpMethod": "POST",
							},
						},
					},
				},
			},
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(fullDoc)
	}))
	defer srv.Close()

	raw, err := loadDiscovery(srv.Client(), ServiceEntry{Service: "pubsub", Version: "v1", DiscoveryURL: srv.URL}, "")
	if err != nil {
		t.Fatalf("loadDiscovery failed: %v", err)
	}

	pruned, methods, err := pruneDiscovery(raw, []string{"pubsub.projects.topics.list"})
	if err != nil {
		t.Fatalf("pruneDiscovery failed: %v", err)
	}
	if len(methods) != 1 || methods[0].ID != "pubsub.projects.topics.list" {
		t.Fatalf("unexpected pruned methods: %+v", methods)
	}
	if _, exists := pruned.Resources["projects"].Resources["topics"].Methods["unused"]; exists {
		t.Fatal("expected unallowlisted method to be pruned")
	}

	clis := scaffoldCLISpecs("pubsub", methods)
	if len(clis) != 1 || clis[0].Command != "pubsub projects topics list" || clis[0].ResponseKey != "items" {
		t.Fatalf("unexpected scaffolded CLI: %+v", clis)
	}
}
