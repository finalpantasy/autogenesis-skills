// Evaluate is a local, dependency-free review tool. Caller-supplied text is data.
package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const maxInput = 16 << 20

var idRE = regexp.MustCompile("^[a-z][a-z0-9_-]{0,63}$")
var deviceRE = regexp.MustCompile("^(con|prn|aux|nul|com[0-9]|lpt[0-9])$")

func validID(v string) bool { return idRE.MatchString(v) && !deviceRE.MatchString(v) }
func newID() string         { var b [16]byte; rand.Read(b[:]); return fmt.Sprintf("r%x", b) }
func nowUTC() string        { return time.Now().UTC().Format(time.RFC3339Nano) }
func digest(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func bounded(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxInput+1))
	if len(b) > maxInput {
		return nil, errors.New("input exceeds 16 MiB")
	}
	return b, err
}

// encoding/json replaces unpaired UTF-16 surrogate escapes with U+FFFD while
// decoding strings. Reject those escapes first so distinct input stays distinct.
func rejectUnpairedSurrogateEscapes(data []byte) error {
	for i := 0; i < len(data); {
		if data[i] != '"' {
			i++
			continue
		}
		i++
		for i < len(data) {
			if data[i] == '"' {
				i++
				break
			}
			if data[i] != '\\' {
				i++
				continue
			}
			if i+1 >= len(data) {
				return nil
			}
			if data[i+1] != 'u' || i+6 > len(data) {
				i += 2
				continue
			}
			codeUnit, valid := parseJSONCodeUnit(data[i+2 : i+6])
			if !valid {
				i += 2
				continue
			}
			if codeUnit >= 0xDC00 && codeUnit <= 0xDFFF {
				return fmt.Errorf("invalid JSON: unpaired UTF-16 surrogate escape")
			}
			if codeUnit >= 0xD800 && codeUnit <= 0xDBFF {
				lowStart := i + 6
				if lowStart+6 > len(data) || data[lowStart] != '\\' || data[lowStart+1] != 'u' {
					return fmt.Errorf("invalid JSON: unpaired UTF-16 surrogate escape")
				}
				low, valid := parseJSONCodeUnit(data[lowStart+2 : lowStart+6])
				if !valid || low < 0xDC00 || low > 0xDFFF {
					return fmt.Errorf("invalid JSON: unpaired UTF-16 surrogate escape")
				}
				i = lowStart + 6
				continue
			}
			i += 6
		}
	}
	return nil
}

func parseJSONCodeUnit(hex []byte) (uint16, bool) {
	var value uint16
	for _, digit := range hex {
		value <<= 4
		switch {
		case digit >= '0' && digit <= '9':
			value |= uint16(digit - '0')
		case digit >= 'a' && digit <= 'f':
			value |= uint16(digit-'a') + 10
		case digit >= 'A' && digit <= 'F':
			value |= uint16(digit-'A') + 10
		default:
			return 0, false
		}
	}
	return value, true
}

// encoding/json otherwise accepts duplicate names, case aliases and null scalars.
func decode(b []byte, dst any) error {
	if len(b) > maxInput || !utf8.Valid(b) || !json.Valid(b) {
		return errors.New("expected one valid UTF-8 JSON value within 16 MiB")
	}
	if err := rejectUnpairedSurrogateEscapes(b); err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err := shape(d, reflect.TypeOf(dst), 0); err != nil {
		return err
	}
	d = json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(dst)
}
func shape(d *json.Decoder, t reflect.Type, depth int) error {
	if depth > 48 {
		return errors.New("JSON nesting exceeds 48 levels")
	}
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == reflect.TypeOf(json.RawMessage{}) || t != nil && t.Kind() == reflect.Interface {
		t = nil
	}
	tok, err := d.Token()
	if err != nil {
		return err
	}
	if tok == nil {
		return errors.New("null is not a value here")
	}
	switch tok {
	case json.Delim('{'):
		fields := map[string]reflect.Type{}
		if t != nil && t.Kind() == reflect.Struct {
			for i := 0; i < t.NumField(); i++ {
				f := t.Field(i)
				name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
				if name == "" {
					name = f.Name
				}
				if f.IsExported() && name != "-" {
					fields[name] = f.Type
				}
			}
		}
		seen := map[string]bool{}
		for d.More() {
			k, err := d.Token()
			if err != nil {
				return err
			}
			key, ok := k.(string)
			if !ok || seen[key] {
				return errors.New("invalid or repeated JSON key")
			}
			seen[key] = true
			var inner reflect.Type
			if t != nil {
				switch t.Kind() {
				case reflect.Map:
					inner = t.Elem()
				case reflect.Struct:
					inner = fields[key]
					if inner == nil {
						return fmt.Errorf("unknown field %q", key)
					}
				default:
					return errors.New("unexpected object")
				}
			}
			if err := shape(d, inner, depth+1); err != nil {
				return err
			}
		}
		_, err = d.Token()
	case json.Delim('['):
		var inner reflect.Type
		if t != nil {
			if t.Kind() != reflect.Slice && t.Kind() != reflect.Array {
				return errors.New("unexpected list")
			}
			inner = t.Elem()
		}
		for d.More() {
			if err := shape(d, inner, depth+1); err != nil {
				return err
			}
		}
		_, err = d.Token()
	}
	return err
}

type handler func(*Store, []byte) (any, error)

var commands = map[string]handler{}

func register(name string, fn handler) {
	if commands[name] != nil {
		panic("duplicate command " + name)
	}
	commands[name] = fn
}
func usage() string {
	var names []string
	for n := range commands {
		names = append(names, n)
	}
	slices.Sort(names)
	return "go run . COMMAND [-store ABSOLUTE_FOLDER] < request.json\nCommands: " + strings.Join(names, ", ") + "\nSee ../../references/commands.md for requests and privacy boundaries."
}
func execute(args []string, in io.Reader) (any, error) {
	if len(args) == 0 || commands[args[0]] == nil {
		return nil, errors.New(usage())
	}
	fs := flag.NewFlagSet("evaluate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	folder := fs.String("store", "", "private storage directory")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return nil, errors.New(usage())
	}
	if *folder == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		*folder = filepath.Join(home, ".agent-experiments")
	}
	if !filepath.IsAbs(*folder) {
		return nil, errors.New("-store must be absolute")
	}
	b, err := bounded(in)
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(bytes.TrimSpace(b), []byte("{")) {
		return nil, errors.New("expected JSON object on stdin")
	}
	return commands[args[0]](&Store{Root: filepath.Clean(*folder)}, b)
}
func main() {
	if len(os.Args) == 2 && (os.Args[1] == "help" || os.Args[1] == "--help") {
		fmt.Println(usage())
		return
	}
	result, err := execute(os.Args[1:], os.Stdin)
	if err != nil {
		json.NewEncoder(os.Stderr).Encode(map[string]string{"error": err.Error()})
		os.Exit(2)
	}
	if err = json.NewEncoder(os.Stdout).Encode(result); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}
