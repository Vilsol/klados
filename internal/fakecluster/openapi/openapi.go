// Package openapi has a fake API server publish the schemas of Kubernetes' own kinds, by
// which editors complete and check a text. They are made from the Go types, which have
// the descriptions; what only comments say (enums, defaults, some optional fields) is
// missing. For other kinds there is none, as for a CRD that has no schema.
package openapi

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/scheme"
)

type object = map[string]any

// Handler answers /openapi/v3/api/v1 and /openapi/v3/apis/<group>/<version>; next has the rest.
func Handler(next http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /openapi/v3/api/{version}", publish)
	mux.HandleFunc("GET /openapi/v3/apis/{group}/{version}", publish)
	mux.Handle("/", next)
	return mux
}

func publish(w http.ResponseWriter, r *http.Request) {
	gv := schema.GroupVersion{Group: r.PathValue("group"), Version: r.PathValue("version")}
	all := schemas{}
	for kind, t := range scheme.Scheme.KnownTypes(gv) {
		if strings.HasPrefix(t.PkgPath(), "k8s.io/api/") {
			all.ref(t)
			all[name(t)]["x-kubernetes-group-version-kind"] = []object{{"group": gv.Group, "version": gv.Version, "kind": kind}}
		}
	}
	if len(all) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(object{"openapi": "3.0.0", "components": object{"schemas": all}})
}

// schemas are by name, such as io.k8s.api.core.v1.Pod.
type schemas map[string]object

func name(t reflect.Type) string {
	return "io.k8s." + strings.ReplaceAll(strings.TrimPrefix(t.PkgPath(), "k8s.io/"), "/", ".") + "." + t.Name()
}

func (all schemas) ref(t reflect.Type) object {
	if _, ok := all[name(t)]; !ok {
		s := object{}
		all[name(t)] = s // before its fields, which may be of the same type
		all.define(t, s)
	}
	return object{"$ref": "#/components/schemas/" + name(t)}
}

func (all schemas) define(t reflect.Type, s object) {
	switch v := reflect.Zero(t).Interface().(type) {
	case interface{ OpenAPIV3OneOfTypes() []string }:
		for _, of := range v.OpenAPIV3OneOfTypes() {
			one, _ := s["oneOf"].([]object)
			s["oneOf"] = append(one, object{"type": of})
		}
		return
	case interface {
		OpenAPISchemaType() []string
		OpenAPISchemaFormat() string
	}:
		if types := v.OpenAPISchemaType(); len(types) > 0 {
			s["type"] = types[0]
		}
		if format := v.OpenAPISchemaFormat(); format != "" {
			s["format"] = format
		}
		return
	}
	s["type"] = "object"
	props, required := object{}, []string{}
	all.fields(t, props, &required)
	if len(props) > 0 {
		s["properties"] = props
	}
	if len(required) > 0 {
		s["required"] = required
	}
	if about := docs(t)[""]; about != "" {
		s["description"] = about
	}
}

func docs(t reflect.Type) map[string]string {
	if d, ok := reflect.Zero(t).Interface().(interface{ SwaggerDoc() map[string]string }); ok {
		return d.SwaggerDoc()
	}
	return nil
}

func (all schemas) fields(t reflect.Type, props object, required *[]string) {
	about := docs(t)
	for f := range t.Fields() {
		tag := strings.Split(f.Tag.Get("json"), ",")
		switch {
		case f.Anonymous && tag[0] == "":
			all.fields(f.Type, props, required)
			continue
		case tag[0] == "" || tag[0] == "-":
			continue
		}
		s := all.of(f.Type)
		if text := about[tag[0]]; text != "" {
			if s["$ref"] != nil {
				s = object{"allOf": []object{s}}
			}
			s["description"] = text
		}
		props[tag[0]] = s
		if !slices.Contains(tag, "omitempty") && !slices.Contains(tag, "omitzero") {
			*required = append(*required, tag[0])
		}
	}
}

func (all schemas) of(t reflect.Type) object {
	switch t.Kind() {
	case reflect.Pointer:
		return all.of(t.Elem())
	case reflect.Struct:
		return all.ref(t)
	case reflect.Map:
		return object{"type": "object", "additionalProperties": all.of(t.Elem())}
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return object{"type": "string", "format": "byte"}
		}
		return object{"type": "array", "items": all.of(t.Elem())}
	case reflect.String:
		return object{"type": "string"}
	case reflect.Bool:
		return object{"type": "boolean"}
	case reflect.Int, reflect.Int32, reflect.Int64, reflect.Uint32:
		return object{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return object{"type": "number"}
	}
	return object{}
}
