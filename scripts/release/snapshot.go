// Read historical build inputs without checking out or executing code from either revision.
package main

import (
	"archive/tar"
	"encoding/json"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
	"golang.org/x/mod/modfile"
)

type snapshot struct {
	Modules         map[string]string
	Imports         map[string][]string
	Manifests       map[string]json.RawMessage
	Lock, Workspace map[string]any
}

func main() {
	s := snapshot{
		Modules:   make(map[string]string),
		Imports:   make(map[string][]string),
		Manifests: make(map[string]json.RawMessage),
	}
	files := tar.NewReader(os.Stdin)
	for {
		file, err := files.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			panic(err)
		}
		if file.Typeflag != tar.TypeReg || strings.HasSuffix(file.Name, "_test.go") {
			continue
		}
		data, err := io.ReadAll(files)
		if err != nil {
			panic(err)
		}
		dir := path.Dir(file.Name)
		switch path.Base(file.Name) {
		case "go.mod":
			s.Modules[dir] = modfile.ModulePath(data)
		case "package.json":
			s.Manifests[dir] = data
		case "pnpm-lock.yaml":
			err = yaml.Unmarshal(data, &s.Lock)
		case "pnpm-workspace.yaml":
			err = yaml.Unmarshal(data, &s.Workspace)
		default:
			if !strings.HasSuffix(file.Name, ".go") {
				continue
			}
			f, parseErr := parser.ParseFile(token.NewFileSet(), file.Name, data, parser.ImportsOnly)
			if parseErr != nil {
				panic(parseErr)
			}
			for _, imp := range f.Imports {
				name, unquoteErr := strconv.Unquote(imp.Path.Value)
				if unquoteErr != nil {
					panic(unquoteErr)
				}
				s.Imports[dir] = append(s.Imports[dir], name)
			}
		}
		if err != nil {
			panic(err)
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(s); err != nil {
		panic(err)
	}
}
