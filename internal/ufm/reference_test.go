// SPDX-License-Identifier: Apache-2.0

package ufm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/sineferro/libhootl/testing/reference"
)

type object = map[string]any

const about = `This is the part of UFM's REST API by which partitions are managed, as flightpath serves it with
` + "`--ufm-listen`" + `.
Others defined the interface. What is here says what flightpath does, and nothing of what UFM does beyond that.

Every other path or method is refused with 404. A call that is under way when the enclosure of the subnet manager loses
power gets no answer.`

// schemas makes the schemas of types, and keeps those of structs by name.
type schemas struct {
	t        *testing.T
	comments map[string]string // of members, by TYPE.NAME
	named    object
}

func newSchemas(t *testing.T) *schemas {
	s := &schemas{t, map[string]string{}, object{}}
	for _, file := range []string{"calls.go", "ufm.go"} {
		parsed, err := parser.ParseFile(gotoken.NewFileSet(), file, nil, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			if spec, ok := n.(*ast.TypeSpec); ok {
				if of, ok := spec.Type.(*ast.StructType); ok {
					for _, f := range of.Fields.List {
						for _, name := range f.Names {
							s.comments[spec.Name.Name+"."+name.Name] = reference.Text(f.Doc)
						}
					}
				}
			}
			return true
		})
	}
	return s
}

func (s *schemas) of(t reflect.Type) object {
	switch t.Kind() {
	case reflect.Pointer:
		return s.of(t.Elem())
	case reflect.Slice:
		return object{"type": "array", "items": s.of(t.Elem())}
	case reflect.Map:
		return object{"type": "object", "additionalProperties": s.of(t.Elem())}
	case reflect.String:
		return object{"type": "string"}
	case reflect.Bool:
		return object{"type": "boolean"}
	case reflect.Int, reflect.Uint16:
		return object{"type": "integer"}
	case reflect.Float64:
		return object{"type": "number"}
	case reflect.Struct:
	default:
		s.t.Fatalf("%s has no schema", t)
	}
	title := strings.ToUpper(t.Name()[:1]) + t.Name()[1:]
	if _, there := s.named[title]; !there {
		members, required := object{}, []string{}
		s.named[title] = object{"type": "object", "properties": members, "required": required, "additionalProperties": false}
		for f := range t.Fields() {
			as, options, _ := strings.Cut(f.Tag.Get("json"), ",")
			if as == "" {
				continue
			}
			of, about := s.of(f.Type), s.comments[t.Name()+"."+f.Name]
			if about == "" {
				s.t.Errorf("%s.%s has no comment that says what it is", t.Name(), f.Name)
			}
			of["description"] = about
			if values := f.Tag.Get("enum"); values != "" {
				of["enum"] = strings.Split(values, ",")
			}
			members[as] = of
			if options == "" {
				required = append(required, as)
			}
		}
		s.named[title].(object)["required"] = required
	}
	return object{"$ref": "#/components/schemas/" + title}
}

func content(schema object) object { return object{"application/json": object{"schema": schema}} }

func document(t *testing.T) []byte {
	s := newSchemas(t)
	paths := object{}
	for _, r := range new(Server).routes() {
		params := []object{}
		for _, name := range regexp.MustCompile(`{(\w+)}`).FindAllStringSubmatch(r.path, -1) {
			params = append(params, object{"name": name[1], "in": "path", "required": true, "schema": object{"type": "string"},
				"description": "The partition's P_Key, up to 0x7fff."})
		}
		for _, p := range r.params {
			params = append(params, object{"name": p.name, "in": "query", "description": p.about,
				"schema": object{"type": "string", "enum": p.values}})
		}
		answers := []object{}
		for _, a := range r.answers {
			answers = append(answers, s.of(reflect.TypeOf(a)))
		}
		answer := answers[0]
		if len(answers) > 1 {
			answer = object{"anyOf": answers}
		}
		responses := object{"200": object{"description": "It is done.", "content": content(answer)}}
		refusals := maps.Clone(every)
		maps.Copy(refusals, r.refusals)
		for code, why := range refusals {
			responses[strconv.Itoa(code)] = object{"description": why, "content": content(s.of(reflect.TypeFor[refusal]()))}
		}
		call := object{"operationId": r.id, "summary": r.summary, "description": r.about, "tags": []string{r.tag},
			"responses": responses}
		if len(params) > 0 {
			call["parameters"] = params
		}
		if r.body != nil {
			call["requestBody"] = object{"required": true, "content": content(s.of(reflect.TypeOf(r.body)))}
		}
		if paths[root+r.path] == nil {
			paths[root+r.path] = object{}
		}
		paths[root+r.path].(object)[strings.ToLower(r.method)] = call
	}
	var b bytes.Buffer
	out := json.NewEncoder(&b)
	out.SetEscapeHTML(false)
	out.SetIndent("", "  ")
	if err := out.Encode(object{
		"openapi": "3.1.0",
		"info": object{"title": "UFM's REST API, the part that flightpath serves", "version": "v3", "description": about,
			"license": object{"name": "Apache-2.0", "identifier": "Apache-2.0"}},
		"tags": []object{
			{"name": ofFabric, "description": "What the fabric is. These calls change nothing."},
			{"name": ofPartitions, "description": "Which ports may reach each other."},
		},
		"paths":    paths,
		"security": []object{{"token": []string{}}},
		"components": object{"schemas": s.named, "securitySchemes": object{"token": object{"type": "http", "scheme": "basic",
			"description": "What follows `Basic` has to be the content of the file of `--ufm-token-file`, as it is. " +
				"There are no users beside that."}}},
	}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestReference(t *testing.T) {
	reference.Matches(t, "ufm-api.json", string(document(t)))
	seen, kebab := map[string]bool{}, regexp.MustCompile(`^[a-z]+(-[a-z]+)+$`)
	for _, r := range new(Server).routes() {
		if !kebab.MatchString(r.id) || seen[r.id] || r.summary == "" || r.about == "" ||
			r.tag != ofFabric && r.tag != ofPartitions {
			t.Errorf("%s %s needs an id of its own, a summary, a description and a tag", r.method, r.path)
		}
		seen[r.id] = true
	}
}

// told holds answers to the document, and notes which of it was seen.
type told struct {
	paths *http.ServeMux // each by the pattern of its path
	calls map[string]map[string]operation

	// Both by path and method, and the answers by the status too.
	bodies, answers map[string]*jsonschema.Schema
	seen            map[string]bool
}

type operation struct {
	RequestBody any
	Responses   map[string]any
}

func newTold(t *testing.T) *told {
	raw := document(t)
	var d struct {
		Paths map[string]map[string]operation
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	all, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	if err := c.AddResource("api.json", all); err != nil {
		t.Fatal(err)
	}
	schema := func(path, method, of string) *jsonschema.Schema {
		return c.MustCompile("api.json#/paths/" + strings.ReplaceAll(path, "/", "~1") + "/" + method + of +
			"/content/application~1json/schema")
	}
	to := &told{http.NewServeMux(), d.Paths, map[string]*jsonschema.Schema{}, map[string]*jsonschema.Schema{}, map[string]bool{}}
	for path, methods := range d.Paths {
		to.paths.Handle(path, http.NotFoundHandler())
		for method, call := range methods {
			if call.RequestBody != nil {
				to.bodies[path+" "+method] = schema(path, method, "/requestBody")
			}
			for code := range call.Responses {
				to.answers[path+" "+method+" "+code] = schema(path, method, "/responses/"+code)
			}
		}
	}
	return to
}

// holds looks at an answer to a call that is in the document.
func (to *told) holds(r *http.Request, code int, answer string) error {
	_, path := to.paths.Handler(r)
	method := strings.ToLower(r.Method)
	if _, there := to.calls[path][method]; !there {
		return nil
	}
	at := fmt.Sprintf("%s %s %d", path, method, code)
	schema := to.answers[at]
	if schema == nil {
		return fmt.Errorf("%s is not in the document", at)
	}
	to.seen[at] = true
	return valid(schema, answer)
}

func valid(schema *jsonschema.Schema, text string) error {
	v, err := jsonschema.UnmarshalJSON(strings.NewReader(text))
	if err != nil {
		return err
	}
	return schema.Validate(v)
}

// Each call is answered as the document says, with each status that it names.
func TestAnswersAreAsDocumented(t *testing.T) {
	to := newTold(t)
	do := func(tr *trial, method, path, body string) {
		t.Helper()
		code, answer := tr.do(method, path, body)
		if err := to.holds(request(method, path, body), code, answer); err != nil {
			t.Errorf("%s %s %.100s gives %d %s: %v", method, path, body, code, answer, err)
		}
	}
	tr := taken(t)
	do(tr, "POST", bind, first)
	do(tr, "PUT", setQoS, `{"pkey":"0x5","mtu_limit":4,"rate_limit":200,"service_level":3}`)
	do(tr, "PUT", setQoS, `{"pkey":"0x6","mtu_limit":4,"rate_limit":200,"service_level":3}`)
	do(tr, "POST", unbind, `{"pkey":"0x1","guids":["0x99"]}`)
	for _, path := range []string{"app/ufm_version", "app/smconf", "resources/ports", bind, bind + bothOf, bind + "/0x5" + bothOf,
		bind + "/0x7fff" + guidsOf, bind + "/0x6"} {
		do(tr, "GET", path, "")
	}
	for _, c := range bodies {
		do(tr, method(c.path), c.path, c.body)
	}
	tr.breakDisk()
	tr.fabric.asked = func(context.Context) error { return errors.New("no answer") }
	for _, r := range tr.routes() {
		path := strings.Replace(r.path, "{pkey}", "0x5", 1)
		do(tr, r.method, path+"?x=1", "")
		do(tr, r.method, path, strings.Repeat(" ", maxBody+1))
		w, asks := httptest.NewRecorder(), request(r.method, path, "")
		asks.Header.Del("Authorization")
		tr.handler.ServeHTTP(w, asks)
		if err := to.holds(asks, w.Code, w.Body.String()); err != nil {
			t.Errorf("%s %s without a token gives %d %s: %v", r.method, path, w.Code, w.Body, err)
		}
	}
	do(tr, "GET", "resources/ports", "")
	do(tr, "POST", bind, first)
	do(tr, "POST", unbind, `{"pkey":"0x5","guids":["0x11"]}`)
	do(tr, "PUT", setQoS, `{"pkey":"0x5","mtu_limit":2,"rate_limit":10,"service_level":0}`)
	for _, at := range slices.Sorted(maps.Keys(to.answers)) {
		if !to.seen[at] {
			t.Errorf("no call was answered as in %s", at)
		}
	}
}

// The server takes a body that has the members of the document, and neither fewer nor more.
func TestBodiesAreAsDocumented(t *testing.T) {
	to, tr := newTold(t), newTrial(t)
	for _, c := range []struct{ method, path, body string }{
		{"POST", bind, first},
		{"PUT", setQoS, `{"pkey":"0x5","mtu_limit":4,"rate_limit":2.5,"service_level":3}`},
		{"POST", unbind, `{"pkey":"0x5","guids":["0x21"]}`},
	} {
		schema := to.bodies[root+c.path+" "+strings.ToLower(c.method)]
		if schema == nil {
			t.Fatalf("%s %s has no body in the document", c.method, c.path)
		}
		holds := func(members object, good bool) {
			t.Helper()
			b, err := json.Marshal(members)
			if err != nil {
				t.Fatal(err)
			}
			if err := valid(schema, string(b)); (err == nil) != good {
				t.Errorf("the document says of %s: %v", b, err)
			}
			if code, _ := tr.do(c.method, c.path, string(b)); (code == http.StatusOK) != good {
				t.Errorf("%s gives %d", b, code)
			}
		}
		var whole object
		if err := json.Unmarshal([]byte(c.body), &whole); err != nil {
			t.Fatal(err)
		}
		holds(whole, true)
		for name := range whole {
			fewer := maps.Clone(whole)
			delete(fewer, name)
			holds(fewer, false)
		}
		whole["more"] = 1
		holds(whole, false)
	}
}
