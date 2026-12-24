package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strings"
	"unicode/utf8"
)

type rect [4]float64

func scanRect(raw any) (rect, bool) {
	var r rect
	list, ok := raw.([]any)
	if !ok || len(list) != 4 {
		return r, false
	}
	for i, v := range list {
		n, ok := v.(float64)
		if !ok || !(n >= 0 && n <= 1) {
			return r, false
		}
		r[i] = n
	}
	return r, r[2] > r[0] && r[3] > r[1]
}
func (r rect) matches(raw any) bool {
	b, ok := scanRect(raw)
	if !ok {
		return false
	}
	for i := 0; i < 2; i++ {
		w := r[i+2] - r[i]
		overlap := min(r[i+2], b[i+2]) - max(r[i], b[i])
		if w <= 0 || overlap < 0.4*w || b[i+2]-b[i] > 3*w || math.Abs(b[i]+b[i+2]-r[i]-r[i+2]) > 1.5*w {
			return false
		}
	}
	return true
}

func (r rect) pixels(w, h int) image.Rectangle {
	return image.Rect(int(r[0]*float64(w)), int(r[1]*float64(h)), int(math.Ceil(r[2]*float64(w))), int(math.Ceil(r[3]*float64(h))))
}

// Keep the entire row and neighbouring header lines. For the human preview
// only, outline the target outside its border so no ink is covered.
func scanCrop(data []byte, area rect, highlight bool) []byte {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width > 2000 || cfg.Height > 2000 {
		return nil
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	bounds := src.Bounds()
	target := area.pixels(cfg.Width, cfg.Height)
	pad := max(24, min(64, target.Dy()))
	crop := image.Rect(0, target.Min.Y-pad*5, cfg.Width, target.Max.Y+pad*2).Intersect(bounds)
	if highlight {
		crop = image.Rect(target.Min.X-max(240, 12*pad), target.Min.Y-pad*4, target.Max.X+max(240, 12*pad), target.Max.Y+pad*2).Intersect(bounds)
	}
	if crop.Empty() {
		return nil
	}
	zoom := 1
	if crop.Dx() <= 2000 && crop.Dy() <= 800 {
		zoom = 2
	}
	dst := image.NewRGBA(image.Rect(0, 0, zoom*crop.Dx(), zoom*crop.Dy()))
	if zoom == 1 {
		draw.Draw(dst, dst.Bounds(), src, crop.Min, draw.Src)
	} else {
		for y := 0; y < crop.Dy(); y++ {
			for x := 0; x < crop.Dx(); x++ {
				c := src.At(x+crop.Min.X, y+crop.Min.Y)
				for dy := 0; dy < 2; dy++ {
					dst.Set(2*x, 2*y+dy, c)
					dst.Set(2*x+1, 2*y+dy, c)
				}
			}
		}
	}
	if highlight {
		t := target.Sub(crop.Min)
		frame := image.Rectangle{Min: t.Min.Mul(zoom), Max: t.Max.Mul(zoom)}.Inset(-4)
		for y := frame.Min.Y; y < frame.Max.Y; y++ {
			for x := frame.Min.X; x < frame.Max.X; x++ {
				if !image.Pt(x, y).In(frame.Inset(2)) {
					dst.SetRGBA(x, y, color.RGBA{10, 100, 230, 255})
				}
			}
		}
	}
	var buf bytes.Buffer
	if png.Encode(&buf, dst) != nil || buf.Len() > 12<<20 {
		return nil
	}
	return buf.Bytes()
}

const documentCropBudget = 8
const pageCropBudget = 2

// A second reading may repair marks only at corresponding locations. Never
// replace the page with the transcription of a crop.
func (t *transcription) mergeCrop(local transcription, candidates []M, first, last int) bool {
	if !local.complete || len(local.boxes) != last-first || t.partial || t.source != "vlm" {
		return false
	}
	boxes := maps(unpack(pack(M{"items": t.boxes}))["items"])
	text := t.text
	if len(boxes) == 0 && first == 0 && last == len(candidates) && !selectionMark.MatchString(text) {
		// A missing mark can only be inserted at a unique, exact, ordered caption.
		var out strings.Builder
		prev, offset := 0, 0
		for _, b := range local.boxes {
			label := str(b, "label")
			pos := strings.Index(text, label)
			if pos < prev || label == "" || strings.Count(text, label) != 1 || !has([]string{"before", "after"}, str(b, "side")) {
				return false
			}
			left, _ := utf8.DecodeLastRuneInString(text[:pos])
			right, _ := utf8.DecodeRuneInString(text[pos+len(label):])
			if (pos > 0 && !captionBreak(left)) || (pos+len(label) < len(text) && !captionBreak(right)) {
				return false
			}
			if str(b, "side") == "before" {
				pos += len(label)
			}
			chunk := text[prev:pos]
			out.WriteString(chunk)
			offset += utf8.RuneCountInString(chunk)
			out.WriteString(unknownSelection)
			boxes = append(boxes, M{"label": label, "offset": offset, "state": "unknown", "side": b["side"]})
			offset += utf8.RuneCountInString(unknownSelection)
			prev = pos
		}
		out.WriteString(text[prev:])
		text = out.String()
	}
	if len(boxes) != len(candidates) {
		return false
	}
	for i, other := range local.boxes {
		b, c := boxes[first+i], candidates[first+i]
		if prior, ok := scanRect(b["bbox"]); ok && !prior.matches(c["bbox"]) {
			return false
		}
		if str(b, "label") != str(other, "label") || str(b, "row") != str(other, "row") || str(b, "side") != str(other, "side") {
			return false
		}
		if str(b, "state") != "unknown" {
			if str(other, "state") != str(b, "state") {
				return false
			}
			continue
		}
		if str(other, "state") != str(c, "state") || str(c, "tier") != "strong" || flag(b, "position_conflict") {
			return false
		}
		b["state"], b["source"], b["bbox"] = other["state"], "vision_crop", c["bbox"]
		delete(b, "review_id")
		delete(b, "reason")
	}
	updated, ok := rewriteMarks(text, boxes)
	if !ok {
		return false
	}
	t.text, t.boxes = updated, boxes
	if first == 0 && last == len(candidates) && has([]string{missingInventory, shortInventory, missingLocations}, t.gap) {
		t.gap = ""
	}
	t.pending = t.gap != ""
	for _, b := range boxes {
		t.pending = t.pending || str(b, "state") == "unknown"
	}
	if !t.pending {
		t.complete = true
		t.reason = ""
	}
	return true
}

func (s *Server) refineScan(ctx context.Context, o string, model M, data []byte, img M, t *transcription, budget *int) {
	cs := maps(img["candidates"])
	if !t.pending || t.partial || t.text == "" || model == nil || len(cs) == 0 || len(cs) < num(img, "min_checkboxes", 0) || flag(img, "detector_truncated") || *budget < 1 || t.source != "vlm" {
		return
	}
	if t.gap != "" && !has([]string{missingInventory, shortInventory, missingLocations}, t.gap) {
		return
	}
	attempts := 0
	for first := 0; first < len(cs) && attempts < pageCropBudget && *budget > 0 && ctx.Err() == nil; {
		area, ok := scanRect(cs[first]["bbox"])
		if !ok {
			return
		}
		last := first + 1
		for last < len(cs) {
			next, ok := scanRect(cs[last]["bbox"])
			if !ok {
				return
			}
			if next[1] > area[3]+0.07 || next[3]-area[1] > 0.26 || last-first >= 32 {
				break
			}
			area[1] = min(next[1], area[1])
			area[3] = max(next[3], area[3])
			last++
		}
		need := t.gap != "" || len(t.boxes) != len(cs)
		if !need {
			for _, b := range t.boxes[first:last] {
				need = need || str(b, "state") == "unknown"
			}
		}
		// mergeCrop requires independent, strong source evidence for each
		// repaired mark. A second model reading cannot supply that evidence.
		for _, c := range cs[first:last] {
			if str(c, "tier") != "strong" || !has([]string{"checked", "unchecked"}, str(c, "state")) {
				need = false
				break
			}
		}
		if need {
			crop := scanCrop(data, area, false)
			if len(crop) == 0 {
				return
			}
			attempts++
			*budget--
			part := M{"page": img["page"], "locator_label": img["locator_label"], "check_selections": true, "min_checkboxes": last - first, "crop": true}
			local := s.transcribeVision(ctx, o, model, crop, part)
			if t.mergeCrop(local, cs, first, last) && t.complete {
				return
			}
		}
		first = last
	}
}

func candidateCount(img M) int {
	if num(img, "detector_version", 0) == 2 {
		return max(num(img, "min_checkboxes", 0), len(maps(img["candidates"])))
	}
	return num(img, "min_checkboxes", 0)
}

func scanPrompt(img M) string {
	if flag(img, "crop") {
		return "这是含上下文的放大局部。只核对目标行的框及左右选项、行列标题，保留位置顺序。"
	}
	if num(img, "detector_version", 0) != 2 {
		return ""
	}
	hints := []string{}
	for _, c := range maps(img["candidates"]) {
		if len(hints) >= 64 {
			break
		}
		if r, ok := scanRect(c["bbox"]); ok {
			hints = append(hints, fmt.Sprintf("%.3f,%.3f", (r[0]+r[2])/2, (r[1]+r[3])/2))
		}
	}
	return "逐行从左到右核对，注意无框手写勾、涂黑及印章遮挡。位置提示未包含的选项请附 bbox=[左,上,右,下]，坐标按左上原点归一化到 0–1。须独立核对整页，位置提示可能有误或遗漏：" + strings.Join(hints, "；")
}
