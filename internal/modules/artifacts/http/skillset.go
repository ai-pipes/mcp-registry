package http

import (
	"context"
	"net/http"

	"github.com/ai-pipes/mcp-registry/internal/modules/artifacts"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// skillSetEntryDTO is SkillSetEntry: a skill of the caller's set with its current version.
type skillSetEntryDTO struct {
	Slug        string       `json:"slug"`
	Folder      folderRefDTO `json:"folder"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Version     int          `json:"version"`
	Required    bool         `json:"required"`
}

type choicesDTO struct {
	Skills  []string `json:"skills"`
	Folders []string `json:"folders"`
	Hidden  []string `json:"hidden"`
}

type baselineDTO struct {
	Skill  string    `json:"skill"`
	Folder string    `json:"folder"`
	Access accessDTO `json:"access"`
	Mode   string    `json:"mode"`
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (h *handlers) skillSet(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	entries, err := h.art.SkillSetFor(r.Context(), p)
	if err != nil {
		fail(w, r, err)
		return
	}
	out := make([]skillSetEntryDTO, 0, len(entries))
	for _, e := range entries {
		out = append(out, skillSetEntryDTO{
			Slug: e.Slug, Folder: folderRefDTO{Slug: e.FolderSlug, Name: e.FolderName},
			Name: e.Current.Parsed.Name, Description: e.Current.Parsed.Description, Version: e.Current.Number, Required: e.Required,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *handlers) choices(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	c, err := h.art.MyChoices(r.Context(), p)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, choicesDTO{Skills: nonNil(c.Skills), Folders: nonNil(c.Folders), Hidden: nonNil(c.Hidden)})
}

// subscriptionBody is SubscriptionRequest: exactly one of a skill or a folder.
type subscriptionBody struct {
	Skill  *string `json:"skill"`
	Folder *string `json:"folder"`
}

func (h *handlers) subscribe(w http.ResponseWriter, r *http.Request) {
	h.subscription(w, r, h.art.Subscribe)
}

func (h *handlers) unsubscribe(w http.ResponseWriter, r *http.Request) {
	h.subscription(w, r, h.art.Unsubscribe)
}

// subscription reads a SubscriptionRequest and hands it to the use case (not audited: a person's
// own choice, spec 11).
func (h *handlers) subscription(w http.ResponseWriter, r *http.Request, use func(ctx context.Context, cmd artifacts.SubscriptionCommand) error) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	var body subscriptionBody
	if err := httpx.DecodeJSON(r, &body); err != nil {
		fail(w, r, err)
		return
	}
	var f httpx.Fields
	cmd := artifacts.SubscriptionCommand{Principal: p}
	if body.Skill != nil {
		cmd.SkillSlug = slugField(&f, "skill", *body.Skill)
	}
	if body.Folder != nil {
		cmd.FolderSlug = slugField(&f, "folder", *body.Folder)
	}
	f.Check((body.Skill == nil) != (body.Folder == nil), "skill", "give exactly one of skill or folder")
	if err := f.Err(); err != nil {
		fail(w, r, err)
		return
	}
	if err := use(detached(r), cmd); err != nil {
		fail(w, r, err)
		return
	}
	noContent(w)
}

type hiddenBody struct {
	Hidden *bool `json:"hidden"`
}

func (h *handlers) setHidden(w http.ResponseWriter, r *http.Request) {
	p, slug, ok := h.slugParam(w, r, "skill")
	if !ok {
		return
	}
	var body hiddenBody
	if err := httpx.DecodeJSON(r, &body); err != nil {
		fail(w, r, err)
		return
	}
	var f httpx.Fields
	hidden := f.Bool("hidden", body.Hidden)
	if err := f.Err(); err != nil {
		fail(w, r, err)
		return
	}
	if err := h.art.SetHidden(detached(r), artifacts.HideCommand{Principal: p, Slug: slug, Hidden: hidden}); err != nil {
		fail(w, r, err)
		return
	}
	noContent(w)
}

func (h *handlers) listBaselines(w http.ResponseWriter, r *http.Request) {
	p, ok := h.principal(w, r)
	if !ok {
		return
	}
	baselines, err := h.art.ListBaselines(r.Context(), p)
	if err != nil {
		fail(w, r, err)
		return
	}
	out := make([]baselineDTO, 0, len(baselines))
	for _, b := range baselines {
		out = append(out, baselineDTO{Skill: b.Slug, Folder: b.FolderSlug, Access: toAccessDTO(b.Access), Mode: string(b.Mode)})
	}
	writeJSON(w, http.StatusOK, out)
}

// baselineBody is SetBaselineRequest.
type baselineBody struct {
	Access *accessBody `json:"access"`
	Mode   *string     `json:"mode"`
}

func (h *handlers) setBaseline(w http.ResponseWriter, r *http.Request) {
	p, slug, ok := h.slugParam(w, r, "skill")
	if !ok {
		return
	}
	var body baselineBody
	if err := httpx.DecodeJSON(r, &body); err != nil {
		fail(w, r, err)
		return
	}
	var f httpx.Fields
	cmd := artifacts.SetBaselineCommand{Principal: p, Slug: slug, Access: readAccess(&f, "access", body.Access)}
	if body.Mode == nil {
		f.Check(false, "mode", "is required")
	} else {
		cmd.Mode = artifacts.BaselineMode(*body.Mode)
		f.Check(cmd.Mode == artifacts.BaselineDefault || cmd.Mode == artifacts.BaselineRequired, "mode", "must be one of default, required")
	}
	if err := f.Err(); err != nil {
		fail(w, r, err)
		return
	}
	if err := h.art.SetBaseline(detached(r), cmd); err != nil {
		fail(w, r, err)
		return
	}
	noContent(w)
}

func (h *handlers) removeBaseline(w http.ResponseWriter, r *http.Request) {
	p, slug, ok := h.slugParam(w, r, "skill")
	if !ok {
		return
	}
	if err := h.art.RemoveBaseline(detached(r), artifacts.BaselineCommand{Principal: p, Slug: slug}); err != nil {
		fail(w, r, err)
		return
	}
	noContent(w)
}
