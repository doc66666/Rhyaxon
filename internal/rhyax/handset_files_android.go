package rhyax

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// The Android picker creates a private, device-bound cache entry. Only opaque
// handles are accepted from the WebView, never arbitrary paths or content URIs.
type PickedFile struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
	Thumb string `json:"thumb,omitempty"`
	Pages int    `json:"pages,omitempty"`
	Image bool   `json:"image,omitempty"`
}
type mediaRange struct {
	Start, End, From, To int
}
type PhoneMedia struct {
	Files  []PickedFile
	Text   string
	Images []string
	Parts  map[string]mediaRange
}

var pickID = regexp.MustCompile("^[a-f0-9]{32}$")

func pickPath(id string) string { return filepath.Join(os.TempDir(), "pick-"+id) }
func loadPick(id, device string) (PickedFile, error) {
	var meta struct {
		PickedFile
		Device string
	}
	limit := int64(MaxUpload)
	if strings.HasPrefix(device, "dm:") {
		limit = 64 << 20
	}
	invalid := errors.New("附件已失效，请在当前会话重新选择")
	if !pickID.MatchString(id) {
		return PickedFile{}, invalid
	}
	b, err := os.ReadFile(pickPath(id) + ".json")
	if err != nil || len(b) > 128<<10 || json.Unmarshal(b, &meta) != nil || meta.ID != id || meta.Device != device || meta.Bytes < 1 || meta.Bytes > limit || meta.Pages < 0 || meta.Pages > 4096 || len(meta.Name) > 1024 || meta.Name == "" || strings.ContainsAny(meta.Name, "\\/\n\r\x00") {
		return PickedFile{}, invalid
	}
	return meta.PickedFile, nil
}
func DropPicks(device string, ids []string) {
	for _, id := range ids {
		f, err := loadPick(id, device)
		if err != nil {
			continue
		}
		path := pickPath(id)
		for i := 0; i < f.Pages; i++ {
			_ = os.Remove(path + "." + strconv.Itoa(i))
		}
		_ = os.Remove(path)
		_ = os.Remove(path + ".json")
	}
}
func pickData(f PickedFile) ([]byte, error) {
	b, err := os.ReadFile(pickPath(f.ID))
	if err != nil || int64(len(b)) != f.Bytes {
		return nil, errors.New("附件已变更或不存在，请重新选择")
	}
	return b, nil
}
func PhoneDocument(device, id string) (string, []byte, error) {
	f, err := loadPick(id, device)
	if err != nil {
		return "", nil, err
	}
	if f.Bytes > 512<<10 {
		return "", nil, errors.New("电脑会话每次可接收一个 512 KiB 以内的文件")
	}
	b, err := pickData(f)
	return f.Name, b, err
}
func PhoneAttachments(ids []string) (PhoneMedia, error) {
	var media PhoneMedia
	media.Parts = map[string]mediaRange{}
	seen := map[string]bool{}
	var size, visual int64
	var content strings.Builder
	addImage := func(b []byte) error {
		visual += int64(len(b))
		if visual > 8<<20 {
			return errors.New("图片与 PDF 页面合计超过 8 MiB，请分开发送")
		}
		cfg, kind, err := image.DecodeConfig(bytes.NewReader(b))
		if err != nil || kind != "jpeg" && kind != "png" || cfg.Width < 1 || cfg.Height < 1 || int64(cfg.Width)*int64(cfg.Height) > 16000000 {
			return errors.New("无法读取图片，请重新选择")
		}
		media.Images = append(media.Images, "data:image/"+kind+";base64,"+base64.StdEncoding.EncodeToString(b))
		return nil
	}
	for _, id := range ids {
		f, err := loadPick(id, "local")
		if err != nil {
			return media, err
		}
		if seen[id] {
			return media, errors.New("附件选择重复")
		}
		seen[id] = true
		size += f.Bytes
		if size > MaxUpload {
			return media, errors.New("附件合计超过 12 MiB，请分开发送")
		}
		b, err := pickData(f)
		if err != nil {
			return media, err
		}
		fmt.Fprintf(&content, "\n<attachment name=%q>\n", f.Name)
		piece := mediaRange{Start: content.Len(), From: len(media.Images)}
		switch {
		case f.Pages > 0:
			fmt.Fprintf(&content, "PDF · 按页附图，共 %d 页", f.Pages)
			for i := 0; i < f.Pages; i++ {
				page, err := os.ReadFile(pickPath(id) + "." + strconv.Itoa(i))
				if err != nil {
					return media, errors.New("未能读取 PDF 页面，请重新选择")
				}
				if err = addImage(page); err != nil {
					return media, err
				}
			}
		case f.Image:
			if err = addImage(b); err != nil {
				return media, err
			}
			content.WriteString("图片")
		default:
			text, err := documentText(f.Name, b)
			if err != nil {
				return media, fmt.Errorf("%s · %w", f.Name, err)
			}
			content.WriteString(text)
		}
		piece.End = content.Len()
		piece.To = len(media.Images)
		media.Parts[f.ID] = piece
		if content.Len() > MaxUpload {
			return media, errors.New("附件正文过长，请拆分后再发")
		}
		content.WriteString("\n</attachment>")
		media.Files = append(media.Files, f)
	}
	media.Text = content.String()
	return media, nil
}
func documentText(name string, b []byte) (string, error) {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".docx", ".pptx", ".xlsx":
		return officeText(ext, b)
	}
	if len(b) >= 2 && len(b)%2 == 0 && (string(b[:2]) == "\xff\xfe" || string(b[:2]) == "\xfe\xff") {
		words := make([]uint16, 0, len(b)/2)
		for i := 2; i < len(b); i += 2 {
			hi, lo := b[i], b[i+1]
			if b[0] == 255 {
				hi, lo = lo, hi
			}
			words = append(words, uint16(hi)<<8|uint16(lo))
		}
		return string(utf16.Decode(words)), nil
	}
	if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return "", errors.New("本机可读文本、图片、PDF 和 Office 文档，当前格式可切到电脑会话发送")
	}
	return strings.TrimPrefix(string(b), "\ufeff"), nil
}

// Read Office XML without unpacking files to disk or evaluating macros,
// relationships, formulas or external references.
var officeEntry = regexp.MustCompile(`^(word/document|ppt/slides/slide[0-9]+|xl/worksheets/sheet[0-9]+|xl/sharedStrings)\.xml$`)

func officeText(ext string, b []byte) (string, error) {
	invalid := errors.New("文档损坏、加密或没有可提取的文本")
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return "", invalid
	}
	var parts []*zip.File
	remaining := uint64(32 << 20)
	for _, f := range z.File {
		if !officeEntry.MatchString(f.Name) || !strings.HasPrefix(f.Name, map[string]string{".docx": "word/", ".pptx": "ppt/", ".xlsx": "xl/"}[ext]) {
			continue
		}
		if f.UncompressedSize64 > remaining {
			return "", errors.New("文档内容过大，请拆分后再发")
		}
		remaining -= f.UncompressedSize64
		parts = append(parts, f)
	}
	slices.SortFunc(parts, func(a, b *zip.File) int {
		if a.Name == b.Name {
			return 0
		}
		if a.Name == "xl/sharedStrings.xml" {
			return -1
		}
		if b.Name == "xl/sharedStrings.xml" {
			return 1
		}
		if len(a.Name) != len(b.Name) {
			return len(a.Name) - len(b.Name)
		}
		return strings.Compare(a.Name, b.Name)
	})
	var shared []string
	var out strings.Builder
	for _, part := range parts {
		file, err := part.Open()
		if err != nil {
			return "", invalid
		}
		decoder := xml.NewDecoder(io.LimitReader(file, int64(part.UncompressedSize64)+1))
		table := part.Name == "xl/sharedStrings.xml"
		if !table {
			fmt.Fprintf(&out, "\n[%s]\n", strings.TrimSuffix(filepath.Base(part.Name), ".xml"))
		}
		bodyStart := out.Len()
		var cell strings.Builder
		var ref bool
		for {
			token, e := decoder.Token()
			if e == io.EOF {
				break
			}
			if e != nil {
				file.Close()
				return "", invalid
			}
			switch v := token.(type) {
			case xml.StartElement:
				switch v.Name.Local {
				case "c":
					ref = false
					for _, a := range v.Attr {
						if a.Name.Local == "t" {
							ref = a.Value == "s"
						}
						if a.Name.Local == "r" {
							out.WriteString(a.Value + "=")
						}
					}
				case "t", "v":
					var value string
					if decoder.DecodeElement(&value, &v) != nil {
						file.Close()
						return "", invalid
					}
					if table {
						cell.WriteString(value)
						continue
					}
					if ref && v.Name.Local == "v" {
						i, err := strconv.Atoi(value)
						if err != nil || i < 0 || i >= len(shared) {
							file.Close()
							return "", invalid
						}
						value = shared[i]
					}
					out.WriteString(value)
				case "br":
					out.WriteByte('\n')
				case "tab":
					out.WriteByte('\t')
				}
			case xml.EndElement:
				switch v.Name.Local {
				case "si":
					shared = append(shared, cell.String())
					cell.Reset()
				case "p", "row", "tr":
					out.WriteByte('\n')
				case "c", "tc":
					out.WriteByte('\t')
				}
			}
			if out.Len() > MaxUpload {
				file.Close()
				return "", errors.New("文档文本过长，请拆分后再发")
			}
		}
		file.Close()
		if !table && len(parts) == 1 && strings.TrimSpace(out.String()[bodyStart:]) == "" {
			return "", invalid
		}
	}
	if out.Len() == 0 {
		return "", invalid
	}
	return out.String(), nil
}

func (d *HandsetDialog) mediaPath(key string) string {
	return filepath.Join(d.path+".attachments", key+".json")
}
func (d *HandsetDialog) ReadMedia(key string) (PhoneMedia, error) {
	var m PhoneMedia
	if !pickID.MatchString(key) {
		return m, os.ErrNotExist
	}
	b, err := os.ReadFile(d.mediaPath(key))
	if err != nil {
		return m, err
	}
	err = json.Unmarshal(b, &m)
	return m, err
}

// Restore only the small leading index. Do not decode a history of base64
// images every time Android restarts the process.
func (d *HandsetDialog) readIndex(key string) []PickedFile {
	if !pickID.MatchString(key) {
		return nil
	}
	f, err := os.Open(d.mediaPath(key))
	if err != nil {
		return nil
	}
	defer f.Close()
	j := json.NewDecoder(f)
	if t, e := j.Token(); e != nil || t != json.Delim('{') {
		return nil
	}
	if t, e := j.Token(); e != nil || t != "Files" {
		return nil
	}
	var entries []PickedFile
	if j.Decode(&entries) != nil {
		return nil
	}
	return entries
}
func (d *HandsetDialog) Preview(key, id string) (string, []string, error) {
	media, err := d.ReadMedia(key)
	if err != nil {
		return "", nil, err
	}
	part, ok := media.Parts[id]
	if !ok || part.Start < 0 || part.End < part.Start || part.End > len(media.Text) || part.From < 0 || part.To < part.From || part.To > len(media.Images) {
		return "", nil, os.ErrNotExist
	}
	if part.To > part.From {
		return "", media.Images[part.From:part.To], nil
	}
	return media.Text[part.Start:part.End], nil, nil
}
func (d *HandsetDialog) MediaIndex() map[string][]PickedFile {
	d.e.mu.Lock()
	defer d.e.mu.Unlock()
	result := map[string][]PickedFile{}
	rows := d.e.owner().Messages
	for _, row := range rows[max(0, len(rows)-120):] {
		if files := d.files[row.ID]; len(files) > 0 {
			result[row.ID] = files
		}
	}
	return result
}

func samePicks(files []PickedFile, ids []string) bool {
	if len(files) != len(ids) {
		return false
	}
	for i, f := range files {
		if f.ID != ids[i] {
			return false
		}
	}
	return true
}

func ArchivedMessages(path string) ([]Message, map[string][]PickedFile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var messages []Message
	if err = json.Unmarshal(b, &messages); err != nil {
		return nil, nil, err
	}
	index := map[string][]PickedFile{}
	d := &HandsetDialog{path: path}
	for i, m := range messages {
		if m.Role == "user" {
			if files := d.readIndex(m.ID); len(files) > 0 {
				for k := range files {
					files[k].Thumb = ""
				}
				index[m.ID] = files
			}
		}
		if m.Pending {
			messages[i].Text = "上次回复已中断。"
		}
	}
	return messages, index, nil
}
func ArchivedPreview(path, key, id string) (any, error) {
	d := &HandsetDialog{path: path}
	text, images, err := d.Preview(key, id)
	if err != nil {
		return nil, errors.New("该附件未保存在本机")
	}
	return map[string]any{"text": text, "images": images}, nil
}

// Open only a file selected for this specific private chat. Transfer it without
// applying the model's text extraction, image conversion or upload budget.
func ContactPick(epoch, id string) (PickedFile, *os.File, error) {
	meta, err := loadPick(id, "dm:"+epoch)
	if err != nil {
		return meta, nil, err
	}
	f, err := os.Open(pickPath(id))
	if err != nil {
		return meta, nil, err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() != meta.Bytes {
		f.Close()
		return meta, nil, errors.New("附件大小发生变化，请重新选择")
	}
	return meta, f, nil
}
