// Copyright (c) 2016-2026 by Richard A. Wilkes. All rights reserved.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, version 2.0. If a copy of the MPL was not distributed with
// this file, You can obtain one at http://mozilla.org/MPL/2.0/.
//
// This Source Code Form is "Incompatible With Secondary Licenses", as
// defined by the Mozilla Public License, version 2.0.

package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/richardwilkes/toolbox/v2/i18n"
	"github.com/richardwilkes/toolbox/v2/xflag"
	"github.com/richardwilkes/toolbox/v2/xos"
	"github.com/richardwilkes/toolbox/v2/xstrings"
)

func main() {
	xos.AppIdentifier = "com.trollworks.i18n"
	xos.CopyrightStartYear = "2016"
	xos.CopyrightHolder = "Richard A. Wilkes"
	xos.License = "Mozilla Public License 2.0"
	xflag.SetUsage(nil, i18n.Text("Generates a template for a localization file from source code."), "<path> [path...]")
	outPath := flag.String("output", "language.i18n", "The output `path`")
	xos.ExitIfErr(xflag.Parse())
	if *outPath == "" {
		xos.ExitWithMsg(i18n.Text("The output file may not be an empty path."))
	}
	args := flag.Args()
	if len(args) == 0 {
		xos.ExitWithMsg(i18n.Text("At least one path must be specified."))
	}
	kv := make(map[string]string)
	fileSet := token.NewFileSet()
	for _, pathArg := range args {
		var err error
		if pathArg, err = filepath.Abs(pathArg); err == nil {
			// Walk uses Lstat on its root, so it neither reports a dangling symlink nor follows a symlink to a directory
			// unless the path ends in a separator.
			fi, statErr := os.Stat(pathArg)
			if statErr != nil {
				fmt.Fprintln(os.Stderr, statErr)
				xos.Exit(1)
			}
			if fi.IsDir() && !os.IsPathSeparator(pathArg[len(pathArg)-1]) {
				pathArg += string(filepath.Separator)
			}
			walkErr := filepath.Walk(pathArg, func(path string, fi os.FileInfo, err error) error {
				if err != nil {
					return err
				}
				// Paths named on the command line are always scanned, but beneath them the go tool's rules apply.
				if path != pathArg && ignoredByGoTool(fi) {
					if fi.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
				if !fi.IsDir() && filepath.Ext(path) == ".go" {
					fmt.Println(path)
					var file *ast.File
					if file, err = parser.ParseFile(fileSet, path, nil, 0); err != nil {
						fmt.Fprintln(os.Stderr, err)
						xos.Exit(1)
					}
					qualifiers := map[string]bool{"i18n": true}
					dotImported := false
					for _, imp := range file.Imports {
						if p, unquoteErr := strconv.Unquote(imp.Path.Value); unquoteErr == nil && imp.Name != nil &&
							(p == "i18n" || strings.HasSuffix(p, "/i18n")) {
							if imp.Name.Name == "." {
								dotImported = true
							} else {
								qualifiers[imp.Name.Name] = true
							}
						}
					}
					ast.Inspect(file, func(node ast.Node) bool {
						call, ok := node.(*ast.CallExpr)
						if !ok || len(call.Args) == 0 {
							return true
						}
						switch fun := call.Fun.(type) {
						case *ast.SelectorExpr:
							if pkg, isIdent := fun.X.(*ast.Ident); !isIdent || !qualifiers[pkg.Name] ||
								fun.Sel.Name != "Text" {
								return true
							}
						case *ast.Ident:
							if !dotImported || fun.Name != "Text" {
								return true
							}
						default:
							return true
						}
						// Only the first argument is the text to localize. Any arguments that follow are values to
						// be formatted into it, so they must not be extracted, even if they are string literals.
						if v, isConst := stringConstant(call.Args[0]); isConst {
							kv[v] = v
						} else {
							fmt.Fprintf(os.Stderr, "%v: text is not a string literal, so it cannot be extracted\n",
								fileSet.Position(call.Args[0].Pos()))
						}
						return true
					})
				}
				return nil
			})
			if walkErr != nil {
				fmt.Fprintln(os.Stderr, walkErr)
				xos.Exit(1)
			}
		} else {
			fmt.Fprintln(os.Stderr, err)
			xos.Exit(1)
		}
	}

	keys := make([]string, 0, len(kv))
	for key := range kv {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		return xstrings.NaturalLess(keys[i], keys[j], true)
	})
	// Written to a temporary file that replaces the output once complete, so a failure keeps the previous template.
	if err := xos.WriteSafeFileWithMode(*outPath, 0o644, func(out io.Writer) error {
		if _, err := fmt.Fprintf(out, `# Generated on %v
#
# Key-value pairs are defined as one or more lines prefixed with "k:" for the
# key, followed by one or more lines prefixed with "v:" for the value. These
# prefixes are then followed by a quoted string, using escaping rules for Go
# strings where needed. When two or more lines are present in a row, they will
# be concatenated together with an intervening \n character.
#
# Do NOT modify the 'k' values. They are the values as seen in the code.
#
# Replace the 'v' values with the appropriate translation.
`, time.Now().Format(time.RFC1123)); err != nil {
			return err
		}
		for _, key := range keys {
			if _, err := fmt.Fprintln(out); err != nil {
				return err
			}
			for p := range strings.SplitSeq(key, "\n") {
				if _, err := fmt.Fprintf(out, "k:%q\n", p); err != nil {
					return err
				}
			}
			for p := range strings.SplitSeq(key, "\n") {
				if _, err := fmt.Fprintf(out, "v:%q\n", p); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		fmt.Fprintf(os.Stderr, "Unable to write '%s': %s\n", *outPath, err)
		xos.Exit(1)
	}
	xos.Exit(0)
}

// ignoredByGoTool returns true for the files and directories the go tool ignores when matching a pattern such as ./...
func ignoredByGoTool(fi os.FileInfo) bool {
	name := fi.Name()
	if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
		return true
	}
	return fi.IsDir() && (name == "testdata" || name == "vendor")
}

// stringConstant returns the value of expr if it is made only of string literals, parentheses and + operators.
func stringConstant(expr ast.Expr) (string, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			if s, err := strconv.Unquote(e.Value); err == nil {
				return s, true
			}
		}
	case *ast.ParenExpr:
		return stringConstant(e.X)
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			left, leftOK := stringConstant(e.X)
			right, rightOK := stringConstant(e.Y)
			if leftOK && rightOK {
				return left + right, true
			}
		}
	}
	return "", false
}
