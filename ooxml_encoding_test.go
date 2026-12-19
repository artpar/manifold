package manifold_test

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/artpar/manifold"
	"github.com/artpar/manifold/presentation"
)

func packageBytes(t *testing.T, parts map[string][]byte) []byte {
	t.Helper()
	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	for name, data := range parts {
		part, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func xmlWithEncoding(source []byte, order binary.AppendByteOrder) []byte {
	body := strings.TrimPrefix(string(source), "\ufeff")
	if strings.HasPrefix(body, "<?xml ") {
		_, body, _ = strings.Cut(body, "?>")
	}
	if order == nil {
		return []byte("\ufeff" + `<?xml version="1.0" encoding="UTF-8"?>` + body)
	}
	var data []byte
	for _, unit := range utf16.Encode([]rune("\ufeff" + `<?xml version="1.0" encoding='UTF-16' standalone="yes"?>` + body)) {
		data = order.AppendUint16(data, unit)
	}
	return data
}

func TestDOCXXMLPartEncodings(t *testing.T) {
	source := writeFormat(t, &manifold.Document{Blocks: []manifold.Block{
		{Kind: manifold.Paragraph, Runs: []manifold.Run{{Text: "Word Ελληνικά 😀"}}},
	}}, manifold.DOCX)
	want := readFormat(t, source, manifold.DOCX).Text()
	for name, order := range map[string]binary.AppendByteOrder{"UTF-8 BOM": nil, "UTF-16 LE": binary.LittleEndian, "UTF-16 BE": binary.BigEndian} {
		for _, part := range []string{"[Content_Types].xml", "_rels/.rels", "word/document.xml"} {
			t.Run(name+"/"+part, func(t *testing.T) {
				parts := zipParts(t, source)
				parts[part] = xmlWithEncoding(parts[part], order)
				got := readFormat(t, packageBytes(t, parts), manifold.DOCX)
				if got.Text() != want {
					t.Fatalf("text = %q, want %q", got.Text(), want)
				}
			})
		}
	}
}

func TestPPTXXMLPartEncodings(t *testing.T) {
	source := writeFormat(t, presentationFixture(t), manifold.PPTX)
	control := readFormat(t, source, manifold.PPTX)
	for name, order := range map[string]binary.AppendByteOrder{"UTF-8 BOM": nil, "UTF-16 LE": binary.LittleEndian, "UTF-16 BE": binary.BigEndian} {
		t.Run(name, func(t *testing.T) {
			parts := zipParts(t, source)
			for part, data := range parts {
				if strings.HasSuffix(part, ".xml") || strings.HasSuffix(part, ".rels") {
					parts[part] = xmlWithEncoding(data, order)
				}
			}
			input := packageBytes(t, parts)
			got := readFormat(t, input, manifold.PPTX)
			if got.Text() != control.Text() || got.Metadata != control.Metadata {
				t.Fatalf("text or metadata changed: %q, %+v", got.Text(), got.Metadata)
			}
			path := filepath.Join(t.TempDir(), "encoded.pptx")
			if err := os.WriteFile(path, input, 0600); err != nil {
				t.Fatal(err)
			}
			native, err := presentation.Inspect(t.Context(), path)
			if err != nil {
				t.Fatal(err)
			}
			if native.Inspection.Metadata.Title != control.Metadata.Title || len(native.Inspection.Slides) != 2 {
				t.Fatalf("native inspection changed: %+v", native.Inspection)
			}
			var roundTripArchive bytes.Buffer
			if err := manifold.Write(t.Context(), &roundTripArchive, got, manifold.PPTX, manifold.WriteOptions{}); err != nil {
				t.Fatal(err)
			}
			roundTrip := zipParts(t, roundTripArchive.Bytes())
			for part, data := range parts {
				if !bytes.Equal(data, roundTrip[part]) {
					t.Fatalf("unchanged part %s changed encoding or bytes", part)
				}
			}
			// Exercise UTF-8 byte splices for slide text, slide order, and core
			// metadata while keeping other encoded source parts untouched.
			slides := got.Presentation.Slides
			slides[0].Objects[0].Content[0].Runs[0].Text = "Edited 😀. "
			slides[0], slides[1] = slides[1], slides[0]
			got.Metadata.Title = "Edited title 😀"
			var out bytes.Buffer
			if err := manifold.Write(t.Context(), &out, got, manifold.PPTX, manifold.WriteOptions{}); err != nil {
				t.Fatal(err)
			}
			edited := readFormat(t, out.Bytes(), manifold.PPTX)
			if !strings.Contains(edited.Text(), "Edited 😀.") || edited.Presentation.Slides[0].ID != slides[0].ID || edited.Metadata.Title != got.Metadata.Title {
				t.Fatalf("edits were not retained: %q, %+v", edited.Text(), edited.Metadata)
			}
			for _, part := range []string{"[Content_Types].xml", "_rels/.rels", slides[0].Part} {
				if !bytes.Equal(parts[part], edited.Presentation.SourceParts[part]) {
					t.Fatalf("edit modified unrelated source part %s", part)
				}
			}
		})
	}
}

func TestPPTXReportsInvalidCoreProperties(t *testing.T) {
	source, err := os.ReadFile("testdata/real/poi-SampleShow.pptx")
	if err != nil {
		t.Fatal(err)
	}
	control := readFormat(t, source, manifold.PPTX)
	parts := zipParts(t, source)
	const part = "docProps/core.xml"
	parts[part] = []byte("<broken>")
	got := readFormat(t, packageBytes(t, parts), manifold.PPTX)
	if got.Text() != control.Text() || len(got.Presentation.Slides) != len(control.Presentation.Slides) {
		t.Fatal("invalid core properties affected the slides")
	}
	for _, diagnostic := range got.Diagnostics {
		if diagnostic.Code == "pptx_core_properties_invalid" && strings.Contains(diagnostic.Message, part) {
			return
		}
	}
	t.Fatalf("missing core properties diagnostic: %+v", got.Diagnostics)
}
