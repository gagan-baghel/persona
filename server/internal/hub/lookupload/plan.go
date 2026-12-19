// plan.go holds the stateless request planning for uploads and patches: validation, base64 decoding, byte-budget
// accounting, state-map classification, frame normalization and the pure merge/color/manifest plan that produces the
// complete next package file set. The Hub root keeps the locks, the persona.json/.edit byte reads, the atomic disk
// swaps and the broadcasts; it supplies the already-parsed manifest and a file-reading port. This package imports no
// Hub, Store or os filesystem.
package lookupload

import (
	"errors"
	"fmt"
	"image/color"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lookmedia"
)

// MaxLooks is the cap on hub-made uploads, enforced by the root after counting the directory.
const MaxLooks = 50

// StateInput is one state entry's decoded request fields. Its fields stay unexported so the library introduces no
// exported-field record; NewStateInput builds it and the planner reads it inside the package.
type StateInput struct {
	image *string
	crop  *lookmedia.Crop
	mark  *bool
	auto  *bool
}

// NewStateInput builds a StateInput from the HTTP DTO's already-converted crop.
func NewStateInput(image *string, crop *lookmedia.Crop, mark, auto *bool) StateInput {
	return StateInput{image: image, crop: crop, mark: mark, auto: auto}
}

// UploadInput is the decoded POST body the planner validates.
type UploadInput struct {
	name     string
	subtitle string
	image    string
	crop     *lookmedia.Crop
	states   map[string]StateInput
	color    string
}

// NewUploadInput builds an UploadInput.
func NewUploadInput(name, subtitle, image string, crop *lookmedia.Crop, states map[string]StateInput, color string) UploadInput {
	return UploadInput{name: name, subtitle: subtitle, image: image, crop: crop, states: states, color: color}
}

// UploadPlan is the validated, decoded upload ready for BuildFiles.
type UploadPlan struct {
	name        string
	subtitle    string
	colorMode   string
	chosenColor color.NRGBA
	mainFrames  []lookmedia.Frame
	ownStates   map[string]OwnState
}

// Name is the trimmed package name.
func (p *UploadPlan) Name() string { return p.name }

// Subtitle is the trimmed package subtitle.
func (p *UploadPlan) Subtitle() string { return p.subtitle }

// ColorMode is "auto" or the normalized "#RRGGBB" seed.
func (p *UploadPlan) ColorMode() string { return p.colorMode }

// ChosenColor is the explicit theme color (zero for auto).
func (p *UploadPlan) ChosenColor() color.NRGBA { return p.chosenColor }

// MainFrames are the normalized main picture frames.
func (p *UploadPlan) MainFrames() []lookmedia.Frame { return p.mainFrames }

// OwnStates are the decoded user-supplied per-state frames.
func (p *UploadPlan) OwnStates() map[string]OwnState { return p.ownStates }

// PlanUpload validates a POST body and decodes every image before any directory lock is taken. It mirrors the root's
// former uploadLook validation order and budgets.
func PlanUpload(in UploadInput, states []string) (*UploadPlan, error) {
	name, subtitle, err := Names(in.name, in.subtitle)
	if err != nil {
		return nil, err
	}
	colorMode, chosenColor, err := ParseColorChoice(in.color, true)
	if err != nil {
		return nil, err
	}

	// Validate state keys and field shapes + check total image byte budget before decoding any image.
	var totalBytes int64
	mainRaw, err := DecodeBase64(in.image, true)
	if err != nil {
		return nil, err
	}
	totalBytes += int64(len(mainRaw))

	type parsedStateReq struct {
		raw  []byte
		crop *lookmedia.Crop
		mark bool
	}
	stateReqs := make(map[string]parsedStateReq, len(in.states))
	for st, s := range in.states {
		if !isState(st, states) {
			return nil, NewRefusal(http.StatusBadRequest, "bad_state")
		}
		if s.auto != nil && *s.auto {
			return nil, NewRefusal(http.StatusBadRequest, "bad_fields")
		}
		if s.image == nil {
			if s.mark != nil {
				return nil, NewRefusal(http.StatusBadRequest, "mark_without_image")
			}
			return nil, NewRefusal(http.StatusBadRequest, "bad_fields")
		}
		raw, err := DecodeBase64(*s.image, false)
		if err != nil {
			return nil, err
		}
		totalBytes += int64(len(raw))
		if totalBytes > lookmedia.MaxRequestImages {
			return nil, NewRefusal(http.StatusRequestEntityTooLarge, "too_large", i18n.Args{"mb": MaxTotalImageMB})
		}
		mark := true
		if st == "idle" {
			mark = false
		} else if s.mark != nil {
			mark = *s.mark
		}
		stateReqs[st] = parsedStateReq{raw: raw, crop: s.crop, mark: mark}
	}

	mainFrames, err := DecodeAndNormalize(mainRaw, in.crop)
	if err != nil {
		return nil, err
	}

	ownStates := make(map[string]OwnState, len(stateReqs))
	for st, sr := range stateReqs {
		frames, err := DecodeAndNormalize(sr.raw, sr.crop)
		if err != nil {
			return nil, err
		}
		ownStates[st] = NewOwnState(frames, sr.mark)
	}

	return &UploadPlan{
		name:        name,
		subtitle:    subtitle,
		colorMode:   colorMode,
		chosenColor: chosenColor,
		mainFrames:  mainFrames,
		ownStates:   ownStates,
	}, nil
}

// PatchInput is the decoded PATCH body the planner validates before touching disk.
type PatchInput struct {
	name     *string
	subtitle *string
	image    *string
	crop     *lookmedia.Crop
	states   map[string]StateInput
	color    *string
}

// NewPatchInput builds a PatchInput.
func NewPatchInput(name, subtitle, image *string, crop *lookmedia.Crop, states map[string]StateInput, color *string) PatchInput {
	return PatchInput{name: name, subtitle: subtitle, image: image, crop: crop, states: states, color: color}
}

// patchStateUpdate is one validated state update before frame normalization.
type patchStateUpdate struct {
	auto     bool
	raw      []byte
	crop     *lookmedia.Crop
	hasImage bool
	hasMark  bool
	mark     bool
}

// PatchPlan is the validated, base64-decoded PATCH request. Frame normalization and the file merge run after the root
// has read and classified the existing manifest, preserving the former error precedence.
type PatchPlan struct {
	newName     *string
	newSubtitle *string
	newColor    string // "" unchanged, "auto", or "#RRGGBB"
	chosenColor color.NRGBA
	mainCrop    *lookmedia.Crop
	newMainRaw  []byte
	updates     map[string]patchStateUpdate
}

// PreparePatch validates the request inputs that do not depend on disk state and enforces byte budgets before
// decoding. It is called before the directory lock so invalid requests fail with their original precedence.
func PreparePatch(in PatchInput, states []string) (*PatchPlan, error) {
	p := &PatchPlan{mainCrop: in.crop, updates: make(map[string]patchStateUpdate, len(in.states))}
	var totalBytes int64
	if in.name != nil {
		n := strings.TrimSpace(*in.name)
		if n == "" {
			return nil, NewRefusal(http.StatusBadRequest, "no_name")
		}
		if !Text(n) || utf8.RuneCountInString(n) > MaxNameLength {
			return nil, NewRefusal(http.StatusBadRequest, "bad_name", i18n.Args{"max": MaxNameLength})
		}
		p.newName = &n
	}
	if in.subtitle != nil {
		s := strings.TrimSpace(*in.subtitle)
		if !Text(s) || utf8.RuneCountInString(s) > MaxSubtitleLength {
			return nil, NewRefusal(http.StatusBadRequest, "bad_subtitle", i18n.Args{"max": MaxSubtitleLength})
		}
		p.newSubtitle = &s
	}
	if in.color != nil {
		mode, col, err := ParseColorChoice(*in.color, false)
		if err != nil {
			return nil, err
		}
		p.newColor, p.chosenColor = mode, col
	}
	if in.image != nil {
		raw, err := DecodeBase64(*in.image, true)
		if err != nil {
			return nil, err
		}
		p.newMainRaw = raw
		totalBytes += int64(len(raw))
	}

	for st, s := range in.states {
		if !isState(st, states) {
			return nil, NewRefusal(http.StatusBadRequest, "bad_state")
		}
		if s.auto != nil && *s.auto {
			if s.image != nil || s.crop != nil || s.mark != nil {
				return nil, NewRefusal(http.StatusBadRequest, "bad_fields")
			}
			p.updates[st] = patchStateUpdate{auto: true}
			continue
		}
		if s.image != nil {
			raw, err := DecodeBase64(*s.image, false)
			if err != nil {
				return nil, err
			}
			totalBytes += int64(len(raw))
			if totalBytes > lookmedia.MaxRequestImages {
				return nil, NewRefusal(http.StatusRequestEntityTooLarge, "too_large", i18n.Args{"mb": MaxTotalImageMB})
			}
			mark := true
			if st == "idle" {
				mark = false
			} else if s.mark != nil {
				mark = *s.mark
			}
			p.updates[st] = patchStateUpdate{raw: raw, crop: s.crop, hasImage: true, hasMark: true, mark: mark}
			continue
		}
		if s.crop != nil {
			return nil, NewRefusal(http.StatusBadRequest, "bad_fields")
		}
		if s.mark != nil {
			mark := *s.mark
			if st == "idle" {
				mark = false
			}
			p.updates[st] = patchStateUpdate{hasMark: true, mark: mark}
			continue
		}
		return nil, NewRefusal(http.StatusBadRequest, "bad_fields")
	}
	return p, nil
}

// CheckMarks validates mark-only toggles against the existing own states, after the manifest is read and classified.
func (p *PatchPlan) CheckMarks(existing Manifest) error {
	for st, upd := range p.updates {
		if !upd.auto && !upd.hasImage && upd.hasMark {
			if cur, ok := existing.Source().States()[st]; !ok || !cur.Own() {
				return NewRefusal(http.StatusBadRequest, "mark_without_image")
			}
		}
	}
	return nil
}

// FileReader reads one slash-relative package file from the existing look directory. The root supplies the
// filesystem-backed implementation so this package stays I/O-free.
type FileReader func(rel string) ([]byte, error)

// Build decodes the patch images, merges them with the existing package bytes, recomputes colors and returns the
// complete next file set including persona.json plus the final package name (for the root's log). It preserves the
// root's former per-state precedence and error text. now is the clock the root supplies (BuildFiles takes the same
// value): a legacy manifest without uploaded_at stamps the patch time from it.
func (p *PatchPlan) Build(states []string, format int, appIconFallback, id string, existing Manifest, readFile FileReader, now time.Time) (map[string][]byte, string, error) {
	// Decode new main / state images now.
	var newMainFrames []lookmedia.Frame
	if len(p.newMainRaw) > 0 {
		frames, err := DecodeAndNormalize(p.newMainRaw, p.mainCrop)
		if err != nil {
			return nil, "", err
		}
		newMainFrames = frames
	}
	decodedStateFrames := make(map[string][]lookmedia.Frame)
	for st, upd := range p.updates {
		if upd.hasImage {
			frames, err := DecodeAndNormalize(upd.raw, upd.crop)
			if err != nil {
				return nil, "", err
			}
			decodedStateFrames[st] = frames
		}
	}

	// Prepare the complete next package file set.
	files := map[string][]byte{}
	avatarSizes := map[string]string{}
	if len(newMainFrames) > 0 {
		if err := AddAvatarFiles(files, avatarSizes, newMainFrames[0].Image()); err != nil {
			return nil, "", err
		}
		if len(newMainFrames) > 1 {
			b, err := EncodeEditFrames(newMainFrames)
			if err != nil {
				return nil, "", err
			}
			files[EditDir+"/main.png"] = b
		}
	} else {
		for sz, rel := range existing.AvatarSizes() {
			b, err := readFile(rel)
			if err != nil {
				return nil, "", err
			}
			files[rel] = b
			avatarSizes[sz] = rel
		}
		if b, err := readFile(EditDir + "/main.png"); err == nil {
			files[EditDir+"/main.png"] = b
		}
	}

	var cachedMainFrames []lookmedia.Frame
	if len(newMainFrames) > 0 {
		cachedMainFrames = newMainFrames
	}
	loadMainFrames := func() ([]lookmedia.Frame, error) {
		if len(cachedMainFrames) > 0 {
			return cachedMainFrames, nil
		}
		if b, ok := files[EditDir+"/main.png"]; ok {
			anim, err := lookmedia.Decode(b)
			if err != nil {
				return nil, err
			}
			cachedMainFrames = anim.Frames()
			return cachedMainFrames, nil
		}
		// Legacy or still upload: read the largest avatar PNG.
		bestSide := 0
		bestRel := ""
		for sz, rel := range avatarSizes {
			if n, _ := strconv.Atoi(sz); n > bestSide {
				bestSide, bestRel = n, rel
			}
		}
		if bestRel == "" {
			return nil, errors.New("existing uploaded look has no avatar file")
		}
		anim, err := lookmedia.Decode(files[bestRel])
		if err != nil {
			return nil, err
		}
		cachedMainFrames = anim.Frames()
		return cachedMainFrames, nil
	}

	nextSourceStates := make(map[string]SourceState)
	for st, v := range existing.Source().States() {
		if v.Own() {
			nextSourceStates[st] = v
		}
	}
	nextDotStates := make(map[string]DotState, len(states))

	for _, st := range states {
		dotFile := "dot/" + st + ".png"
		editFile := EditDir + "/" + st + ".png"
		upd, hasUpd := p.updates[st]

		switch {
		case hasUpd && upd.auto:
			delete(nextSourceStates, st)
			mf, err := loadMainFrames()
			if err != nil {
				return nil, "", err
			}
			entry, data, err := RenderAutoDotState(st, mf)
			if err != nil {
				return nil, "", err
			}
			files[dotFile] = data
			nextDotStates[st] = entry

		case hasUpd && upd.hasImage:
			stFrames := decodedStateFrames[st]
			editBytes, err := EncodeEditFrames(stFrames)
			if err != nil {
				return nil, "", err
			}
			files[editFile] = editBytes
			entry, data, err := RenderOwnDotState(st, stFrames, upd.mark)
			if err != nil {
				return nil, "", err
			}
			files[dotFile] = data
			nextDotStates[st] = entry
			nextSourceStates[st] = NewSourceState(true, upd.mark)

		case hasUpd && upd.hasMark:
			editBytes, err := readFile(editFile)
			if err != nil {
				return nil, "", fmt.Errorf("load %s: %w", editFile, err)
			}
			anim, err := lookmedia.Decode(editBytes)
			if err != nil {
				return nil, "", err
			}
			files[editFile] = editBytes
			entry, data, err := RenderOwnDotState(st, anim.Frames(), upd.mark)
			if err != nil {
				return nil, "", err
			}
			files[dotFile] = data
			nextDotStates[st] = entry
			nextSourceStates[st] = NewSourceState(true, upd.mark)

		default:
			if cur, own := nextSourceStates[st]; own && cur.Own() {
				// Untouched own state: copy existing dot and .edit files.
				dotBytes, err := readFile(dotFile)
				if err != nil {
					return nil, "", err
				}
				files[dotFile] = dotBytes
				if eb, err := readFile(editFile); err == nil {
					files[editFile] = eb
				}
				if oldSpec, ok := existing.DotStates()[st]; ok && oldSpec.File() != "" {
					nextDotStates[st] = oldSpec
				} else {
					nextDotStates[st] = NewDotState(dotFile)
				}
			} else if len(newMainFrames) > 0 {
				// Automatic state regenerated from new main picture.
				entry, data, err := RenderAutoDotState(st, newMainFrames)
				if err != nil {
					return nil, "", err
				}
				files[dotFile] = data
				nextDotStates[st] = entry
			} else {
				// Untouched automatic state: preserve existing dot bytes and manifest spec.
				dotBytes, err := readFile(dotFile)
				if err != nil {
					return nil, "", err
				}
				files[dotFile] = dotBytes
				if oldSpec, ok := existing.DotStates()[st]; ok && oldSpec.File() != "" {
					nextDotStates[st] = oldSpec
				} else {
					nextDotStates[st] = NewDotState(dotFile)
				}
			}
		}
	}

	nextName := existing.Name()
	if p.newName != nil {
		nextName = *p.newName
	}
	nextSubtitle := existing.Subtitle()
	if p.newSubtitle != nil {
		nextSubtitle = *p.newSubtitle
	}

	nextColors := existing.Colors()
	nextSourceColor := existing.Source().Color()
	switch {
	case p.newColor == "auto":
		mf, err := loadMainFrames()
		if err != nil {
			return nil, "", err
		}
		seed, secondary := lookmedia.ExtractAutoSeed(mf[0].Image())
		pal := lookmedia.Palette(seed, secondary)
		nextColors = &pal
		nextSourceColor = NewSourceColor(lookmedia.FormatHexColor(seed), true)
	case p.newColor != "":
		pal := lookmedia.Palette(p.chosenColor, lookmedia.DefaultSecondary(p.chosenColor))
		nextColors = &pal
		nextSourceColor = NewSourceColor(p.newColor, false)
	case len(newMainFrames) > 0 && (existing.Source().Color() == nil || existing.Source().Color().Auto()):
		seed, secondary := lookmedia.ExtractAutoSeed(newMainFrames[0].Image())
		pal := lookmedia.Palette(seed, secondary)
		nextColors = &pal
		nextSourceColor = NewSourceColor(lookmedia.FormatHexColor(seed), true)
	}

	uploadedAt := existing.Source().UploadedAt()
	if uploadedAt == "" {
		uploadedAt = now.UTC().Truncate(time.Second).Format(time.RFC3339)
	}
	manifestBytes, err := MarshalManifest(format, appIconFallback, id, nextName, nextSubtitle, avatarSizes, nextDotStates, nextColors, NewSource(
		Kind,
		uploadedAt,
		nextSourceColor,
		nextSourceStates,
	))
	if err != nil {
		return nil, "", err
	}
	files["persona.json"] = manifestBytes
	return files, nextName, nil
}

// isState reports whether st is one of the canonical states the root owns.
func isState(st string, states []string) bool {
	for _, x := range states {
		if st == x {
			return true
		}
	}
	return false
}
