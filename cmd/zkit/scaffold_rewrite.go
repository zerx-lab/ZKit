package main

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"html"
	"strconv"
	"strings"
)

const scaffoldMain = "cmd/zkit/main.go"

type scaffoldNames struct {
	brand string
	db    string
	short string
}

// Read source defaults from the selected template, including when --from
// points at another generation. In the copy, update each constant by name.
func rewriteScaffoldDefaults(data []byte, previous *scaffoldNames, current scaffoldNames) []byte {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, scaffoldMain, data, parser.SkipObjectResolution)
	if err != nil {
		return data
	}
	positions := fset.File(file.Package)
	var edits []edit
	for _, decl := range file.Decls {
		group, ok := decl.(*ast.GenDecl)
		if !ok || group.Tok != token.CONST {
			continue
		}
		for _, spec := range group.Specs {
			value := spec.(*ast.ValueSpec)
			for i, name := range value.Names {
				var old *string
				var next string
				switch name.Name {
				case "oldBrand":
					old, next = &previous.brand, current.brand
				case "oldDB":
					old, next = &previous.db, current.db
				default:
					continue
				}
				if i >= len(value.Values) {
					continue
				}
				literal, ok := value.Values[i].(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING {
					continue
				}
				oldValue, err := strconv.Unquote(literal.Value)
				if err != nil {
					continue
				}
				*old = oldValue
				if oldValue != next {
					edits = append(edits, edit{positions.Offset(literal.Pos()), positions.Offset(literal.End()), strconv.Quote(next)})
				}
			}
		}
	}
	if len(edits) == 0 {
		return data
	}
	return applyEdits(data, edits)
}

type rewriter struct {
	oldModule string
	newModule string
	previous  scaffoldNames
	current   scaffoldNames
	web       *strings.Replacer
}

func newRewriter(oldModule, newModule string, previous, current scaffoldNames) rewriter {
	web := []string{oldModule, newModule}
	for _, suffix := range storageKeySuffixes {
		for _, prefix := range []string{"zerx", previous.short} {
			for _, quote := range []string{`"`, "'"} {
				web = append(web, quote+prefix+"."+suffix+quote, quote+current.short+"."+suffix+quote)
			}
		}
	}
	return rewriter{
		oldModule: oldModule,
		newModule: newModule,
		previous:  previous,
		current:   current,
		web:       strings.NewReplacer(web...),
	}
}

func (r rewriter) rewrite(rel string, data []byte) []byte {
	switch {
	case rel == "go.mod":
		return fixGoMod(data, r.newModule)
	case strings.HasSuffix(rel, ".pb.go"), strings.HasSuffix(rel, "_pb.ts"):
		// Copy embedded protobuf descriptors verbatim.
		return data
	case strings.HasSuffix(rel, ".go"):
		if pairs := r.namingPairs(rel); len(pairs) > 0 {
			data = replaceText(data, strings.NewReplacer(pairs...))
		}
		return fixGoImports(data, rel, r.oldModule, r.newModule)
	case isBinary(data):
		return data
	}
	if pairs := r.namingPairs(rel); len(pairs) > 0 {
		return replaceText(data, strings.NewReplacer(append(pairs, r.oldModule, r.newModule)...))
	}
	if strings.HasPrefix(rel, "web/") {
		return replaceText(data, r.web)
	}
	if r.oldModule != r.newModule && bytes.Contains(data, []byte(r.oldModule)) {
		return bytes.ReplaceAll(data, []byte(r.oldModule), []byte(r.newModule))
	}
	return data
}

func replaceText(data []byte, r *strings.Replacer) []byte {
	original := string(data)
	if rewritten := r.Replace(original); rewritten != original {
		return []byte(rewritten)
	}
	return data
}

// Match the field or artifact along with its old value. Brand, database, and
// binary names can all be the same, including ordinary source words like app.
func (r rewriter) namingPairs(rel string) []string {
	var pairs []string
	add := func(before, old, next, after string) {
		if old != next {
			pairs = append(pairs, before+old+after, before+next+after)
			if strings.HasSuffix(after, "\n") {
				crlf := strings.TrimSuffix(after, "\n") + "\r\n"
				pairs = append(pairs, before+old+crlf, before+next+crlf)
			}
		}
	}
	brand := func(before, after string) { add(before, r.previous.brand, r.current.brand, after) }
	brandHTML := func(before, after string) {
		escape := func(value string) string {
			return strings.ReplaceAll(html.EscapeString(value), "`", "&#96;")
		}
		add(before, escape(r.previous.brand), escape(r.current.brand), after)
	}
	brandQuoted := func(before, after string) {
		add(before, strconv.Quote(r.previous.brand), strconv.Quote(r.current.brand), after)
	}
	db := func(before, after string) { add(before, r.previous.db, r.current.db, after) }
	short := func(before, after string) { add(before, r.previous.short, r.current.short, after) }

	switch rel {
	case ".env.example":
		db("DB_DSN=postgresql://localhost:5432/", "?")
		db("DB_DSN=file:", ".db?")
		db("STORAGE_S3_BUCKET=", "\n")
		db("STORAGE_S3_PUBLIC_URL=http://localhost:9000/", "\n")
		brand("SMTP_FROM_NAME=", "\n")
	case ".env.production.example":
		db("POSTGRES_DB=", "\n")
		short("ZKIT_PGDATA_VOLUME=", "_pgdata")
		short("ZKIT_UPLOADS_VOLUME=", "_uploads")
	case "docker-compose.yml":
		db("${POSTGRES_DB:-", "}")
		short("${ZKIT_APP_IMAGE:-", ":")
		short("${ZKIT_PGDATA_VOLUME:-", "_pgdata}")
		short("${ZKIT_UPLOADS_VOLUME:-", "_uploads}")
	case "Taskfile.yml", "taskfiles/backend.yml", ".github/workflows/ci.yml":
		short("bin/", "{{")
		short("bin/", "\n")
		short("bin/", "-linux-amd64")
		short("name: ", "-linux-amd64")
	case "taskfiles/docker.yml":
		short("-t ", ":")
		short("-e JWT_SECRET ", ":")
	case ".github/workflows/database-acceptance.yml":
		short("POSTGRES_DB: ", "_test\n")
		short("MYSQL_DATABASE: ", "_test\n")
		short("@localhost:5432/", "_test?")
		short("@tcp(127.0.0.1:3306)/", "_test?")
	case "ops/compose-acceptance.sh":
		db("psql -U zerx -d ", " -Atc")
		short(`image="`, "-ops:")
	case "web/package.json", "web/bun.lock":
		short(`"name": "`, `-web"`)
	case "web/index.html", "internal/server/docs.go":
		brandHTML("<title>", "</title>")
		brandHTML("<title>", " API</title>")
	case "web/public/favicon.svg", "web/src/components/brand-logo.tsx":
		brandHTML(`aria-label="`, `"`)
	case "web/src/lib/i18n/locales/en.ts", "web/src/lib/i18n/locales/zh.ts":
		brandQuoted("app: { name: ", ",")
	case "internal/config/config.go":
		db("envDefault:\"file:", ".db?")
		add(`env:"SMTP_FROM_NAME" envDefault:`, quoteStructTag(r.previous.brand), quoteStructTag(r.current.brand), "`")
	case "internal/service/auth_extra.go":
		brandQuoted("issuer = ", "\n")
	case "README.md", "AGENTS.md":
		brand("# ", "\n")
		brand("# ", " — AI 开发指南")
		short("bin/", "\n")
		short("bin/", "-linux-amd64")
		short("bin/", "[.exe]")
	}
	return pairs
}

// Struct tag values are quoted strings inside a raw Go string literal.
func quoteStructTag(value string) string {
	return strings.ReplaceAll(strconv.Quote(value), "`", `\x60`)
}
