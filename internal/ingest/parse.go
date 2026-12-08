package ingest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	pdf "github.com/Detective-XH/gopdf"
)

// ReadDoc loads markdown or PDF text from path.
func ReadDoc(path string) (title, text string, err error) {
	ext := strings.ToLower(filepath.Ext(path))
	base := strings.TrimSuffix(filepath.Base(path), ext)
	switch ext {
	case ".md", ".txt", ".markdown":
		b, err := os.ReadFile(path)
		if err != nil {
			return "", "", err
		}
		return base, string(b), nil
	case ".pdf":
		t, err := readPDF(path)
		if err != nil {
			return "", "", err
		}
		return base, t, nil
	default:
		return "", "", fmt.Errorf("unsupported file type %s", ext)
	}
}

func readPDF(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	r, err := pdf.NewReader(f, st.Size())
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for i := 1; i <= r.NumPage(); i++ {
		page := r.Page(i)
		if page.V.IsNull() {
			continue
		}
		s, err := page.GetPlainText(nil)
		if err != nil {
			return "", err
		}
		b.WriteString(s)
		b.WriteByte('\n')
	}
	return b.String(), nil
}
