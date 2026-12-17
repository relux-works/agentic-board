package domain

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/relux-works/agentic-board/internal/model"
)

func bounded(r io.Reader) ([]byte, error) {
	if r == nil {
		return nil, model.NewError(model.CodeInvalidResource, "file content required")
	}
	data, err := io.ReadAll(io.LimitReader(r, model.MaxResourceBytes+1))
	if err == nil && len(data) > model.MaxResourceBytes {
		return nil, model.NewError(model.CodePayloadTooLarge, "resource exceeds size limit")
	}
	return data, err
}

func readBytes(ctx context.Context, b BlobReader, sha string) ([]byte, error) {
	r, err := b.ReadBlob(ctx, sha, -1)
	if err != nil {
		return nil, err
	}
	data, err := bounded(r)
	return data, errors.Join(err, r.Close())
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func resourceIndex(el *model.Element, name string) int {
	return slices.IndexFunc(el.Resources, func(r model.Resource) bool { return r.Name == name })
}

func (e *Engine) AttachResource(ctx context.Context, id string, in model.ResourceInput, content io.Reader, expected *model.Revision) (model.Resource, model.Revision, error) {
	if !model.ValidElementID(id) {
		return model.Resource{}, 0, invalid("invalid element ID")
	}
	if err := model.ValidateResourceName(in.Name); err != nil {
		return model.Resource{}, 0, err
	}
	if err := model.ValidateResourceDescription(in.Description); err != nil {
		return model.Resource{}, 0, err
	}
	var data []byte
	res := model.Resource{Name: in.Name, Kind: in.Kind, Description: in.Description, CreatedAt: e.nowUTC()}
	switch in.Kind {
	case model.ResourceKindFile:
		var err error
		data, err = bounded(content)
		if err != nil {
			return model.Resource{}, 0, err
		}
		res.Size = int64(len(data))
		res.SHA256 = digest(data)
	case model.ResourceKindLink:
		if err := model.ValidateLinkURI(in.URI); err != nil {
			return model.Resource{}, 0, err
		}
		res.URI = in.URI
	default:
		return model.Resource{}, 0, model.NewError(model.CodeInvalidResource, "invalid resource kind")
	}
	rev, err := e.write(ctx, expected, func(s *model.BoardState, stager BlobStager) error {
		el, err := lookup(s, id)
		if err != nil {
			return err
		}
		if res.Kind == model.ResourceKindFile {
			if err := stager.StageBlob(res.SHA256, data); err != nil {
				return err
			}
		}
		i := resourceIndex(el, in.Name)
		if i >= 0 {
			el.Resources[i] = res
		} else {
			el.Resources = append(el.Resources, res)
		}
		el.UpdatedAt = res.CreatedAt
		return nil
	})
	if err != nil {
		return model.Resource{}, 0, err
	}
	return res, rev, nil
}

func (e *Engine) ListResources(ctx context.Context, id string) ([]model.Resource, model.Revision, error) {
	el, rev, err := e.Get(ctx, id)
	if err != nil {
		return nil, 0, err
	}
	if el.Resources == nil {
		return []model.Resource{}, rev, nil
	}
	return el.Resources, rev, nil
}

func (e *Engine) ReadResource(ctx context.Context, id, name string) (model.Resource, io.ReadCloser, model.Revision, error) {
	if !model.ValidElementID(id) {
		return model.Resource{}, nil, 0, invalid("invalid element ID")
	}
	if err := model.ValidateResourceName(name); err != nil {
		return model.Resource{}, nil, 0, err
	}
	var (
		r   io.ReadCloser
		res model.Resource
		rev model.Revision
	)
	err := e.backend.View(ctx, func(s *model.BoardState, b BlobReader) error {
		el, err := lookup(s, id)
		if err != nil {
			return err
		}
		i := resourceIndex(el, name)
		if i < 0 {
			return missing(name)
		}
		res = el.Resources[i]
		rev = s.Revision
		switch res.Kind {
		case model.ResourceKindLink:
			r = io.NopCloser(strings.NewReader(res.URI))
			return nil
		case model.ResourceKindFile:
			if !model.ValidSHA256(res.SHA256) || res.Size < 0 || res.Size > model.MaxResourceBytes {
				return model.NewError(model.CodeStorageError, "corrupt resource metadata")
			}
			r, err = b.ReadBlob(ctx, res.SHA256, res.Size)
			return err
		default:
			return model.NewError(model.CodeInvalidResource, "unknown resource kind")
		}
	})
	if err != nil {
		return model.Resource{}, nil, 0, err
	}
	return res, r, rev, nil
}

func (e *Engine) RemoveResource(ctx context.Context, id, name string, expected *model.Revision) (model.Revision, error) {
	if !model.ValidElementID(id) {
		return 0, invalid("invalid element ID")
	}
	if err := model.ValidateResourceName(name); err != nil {
		return 0, err
	}
	return e.write(ctx, expected, func(s *model.BoardState, _ BlobStager) error {
		el, err := lookup(s, id)
		if err != nil {
			return err
		}
		i := resourceIndex(el, name)
		if i < 0 {
			return missing(name)
		}
		el.Resources = slices.Delete(el.Resources, i, i+1)
		if len(el.Resources) == 0 {
			el.Resources = nil
		}
		el.UpdatedAt = e.nowUTC()
		return nil
	})
}

func (e *Engine) Export(ctx context.Context) (model.Snapshot, error) {
	var snap model.Snapshot
	err := e.backend.View(ctx, func(s *model.BoardState, b BlobReader) error {
		// Pre-check total logical blob bytes before reading payloads.
		var totalBlobBytes int64
		for _, el := range s.Elements {
			for _, r := range el.Resources {
				if r.Kind == model.ResourceKindFile {
					if r.Size < 0 || r.Size > model.MaxResourceBytes {
						return model.NewError(model.CodeStorageError, "invalid stored resource size")
					}
					totalBlobBytes += r.Size
					if totalBlobBytes > model.MaxSnapshotBlobsBytes {
						return model.NewError(model.CodePayloadTooLarge, "snapshot blob total exceeds limit")
					}
				}
			}
		}
		counters := map[string]uint64{}
		for k, v := range s.Counters {
			counters[k] = v
		}
		elems := make([]model.Element, len(s.Elements))
		for i, el := range s.Elements {
			elems[i] = cloneElement(el)
		}
		snap = model.Snapshot{
			Project:       s.Project,
			SchemaVersion: s.SchemaVersion,
			Revision:      s.Revision,
			Counters:      counters,
			Elements:      elems,
			Blobs:         map[string][]byte{},
		}
		var actualBlobBytes int64
		for _, el := range elems {
			for _, r := range el.Resources {
				if r.Kind != model.ResourceKindFile {
					continue
				}
				if !model.ValidSHA256(r.SHA256) {
					return model.NewError(model.CodeStorageError, "corrupt resource digest")
				}
				data, err := readBytes(ctx, b, r.SHA256)
				if err != nil {
					return err
				}
				if int64(len(data)) != r.Size || digest(data) != r.SHA256 {
					return model.NewError(model.CodeStorageError, "blob integrity mismatch on export: "+r.Name)
				}
				actualBlobBytes += int64(len(data))
				if actualBlobBytes > model.MaxSnapshotBlobsBytes {
					return model.NewError(model.CodePayloadTooLarge, "snapshot blob total exceeds limit")
				}
				snap.Blobs[key(el.ID)+"/"+r.Name] = data
			}
		}
		raw, err := json.Marshal(snap)
		if err != nil {
			return model.WrapError(model.CodeStorageError, "marshal snapshot", err)
		}
		if len(raw) > model.MaxSnapshotBytes {
			return model.NewError(model.CodePayloadTooLarge, "serialized snapshot exceeds size limit")
		}
		return nil
	})
	if err != nil {
		return model.Snapshot{}, err
	}
	return snap, nil
}

func ValidateSnapshot(snap model.Snapshot) (model.BoardState, map[string][]byte, error) {
	if snap.Counters == nil || snap.Elements == nil || snap.Blobs == nil {
		return model.BoardState{}, nil, invalid("snapshot requires non-null counters, elements, and blobs")
	}
	if !model.ValidProjectID(snap.Project) || snap.SchemaVersion != model.SchemaVersion {
		return model.BoardState{}, nil, invalid("invalid project or schema version")
	}
	if len(snap.Elements) > model.MaxElements {
		return model.BoardState{}, nil, model.NewError(model.CodePayloadTooLarge, "element limit exceeded")
	}
	s := model.BoardState{
		Project:       snap.Project,
		SchemaVersion: snap.SchemaVersion,
		Counters:      map[string]uint64{},
		Elements:      make([]model.Element, len(snap.Elements)),
	}
	for t, n := range snap.Counters {
		if !model.ValidType(t) || n > 99999999 {
			return model.BoardState{}, nil, invalid("invalid counter")
		}
		s.Counters[t] = n
	}
	ids := map[string]bool{}
	files := map[string]bool{}
	byDigest := map[string][]byte{}
	var totalBlobBytes int64

	for i, src := range snap.Elements {
		el := cloneElement(src)
		prefix, ordinal, canonical := model.ParseCanonicalElementID(el.ID)
		if ids[el.ID] || !canonical || !model.ValidType(el.Type) || prefix != key(el.Type) ||
			strings.TrimSpace(el.Title) == "" || !model.ValidStatus(el.Status) || !model.ValidPriority(el.Priority) {
			return model.BoardState{}, nil, invalid("invalid or duplicate element: " + el.ID)
		}
		if el.ParentID != "" {
			if _, _, ok := model.ParseCanonicalElementID(el.ParentID); !ok {
				return model.BoardState{}, nil, invalid("non-canonical parent ID: " + el.ParentID)
			}
		}
		if err := validateSingleLines(
			[2]string{"title", el.Title},
			[2]string{"repo", el.Repo},
			[2]string{"assignee", el.Assignee},
			[2]string{"branch", el.Branch},
			[2]string{"commit_sha", el.CommitSHA},
		); err != nil {
			return model.BoardState{}, nil, err
		}
		if err := validateLabels(el.Labels); err != nil {
			return model.BoardState{}, nil, err
		}
		for _, item := range el.Checklist {
			if strings.TrimSpace(item.Text) == "" {
				return model.BoardState{}, nil, invalid("empty checklist item in snapshot")
			}
		}
		for j := range el.Notes {
			n := &el.Notes[j]
			if strings.TrimSpace(n.Text) == "" {
				return model.BoardState{}, nil, invalid("empty note text in snapshot")
			}
			if err := model.ValidateSingleLine("note_author", n.Author); err != nil {
				return model.BoardState{}, nil, err
			}
			n.CreatedAt = n.CreatedAt.UTC().Round(0)
		}
		ids[el.ID] = true
		if ordinal > s.Counters[el.Type] {
			s.Counters[el.Type] = ordinal
		}
		for j, b := range el.BlockedBy {
			if _, _, ok := model.ParseCanonicalElementID(b); !ok {
				return model.BoardState{}, nil, invalid("non-canonical blocker ID in snapshot")
			}
			el.BlockedBy[j] = b
		}
		el.BlockedBy = model.UniqueSorted(el.BlockedBy)
		el.Labels = model.NormalizeLabels(el.Labels)
		el.CreatedAt = el.CreatedAt.UTC().Round(0)
		el.UpdatedAt = el.UpdatedAt.UTC().Round(0)

		names := map[string]bool{}
		for j := range el.Resources {
			r := &el.Resources[j]
			r.CreatedAt = r.CreatedAt.UTC().Round(0)
			if err := model.ValidateResourceName(r.Name); err != nil {
				return model.BoardState{}, nil, err
			}
			if err := model.ValidateResourceDescription(r.Description); err != nil {
				return model.BoardState{}, nil, err
			}
			if names[r.Name] {
				return model.BoardState{}, nil, model.NewError(model.CodeInvalidResource, "duplicate resource: "+r.Name)
			}
			names[r.Name] = true
			switch r.Kind {
			case model.ResourceKindLink:
				if err := model.ValidateLinkURI(r.URI); err != nil {
					return model.BoardState{}, nil, err
				}
			case model.ResourceKindFile:
				if !model.ValidSHA256(r.SHA256) {
					return model.BoardState{}, nil, model.NewError(model.CodeInvalidResource, "invalid resource digest: "+r.Name)
				}
				blobKey := el.ID + "/" + r.Name
				data, ok := snap.Blobs[blobKey]
				if !ok {
					return model.BoardState{}, nil, model.NewError(model.CodeInvalidResource, "missing blob: "+blobKey)
				}
				if len(data) > model.MaxResourceBytes {
					return model.BoardState{}, nil, model.NewError(model.CodePayloadTooLarge, blobKey)
				}
				totalBlobBytes += int64(len(data))
				if totalBlobBytes > model.MaxSnapshotBlobsBytes {
					return model.BoardState{}, nil, model.NewError(model.CodePayloadTooLarge, "snapshot blob total exceeds limit")
				}
				if r.Size != int64(len(data)) || r.SHA256 != digest(data) {
					return model.BoardState{}, nil, model.NewError(model.CodeInvalidResource, "blob metadata mismatch: "+blobKey)
				}
				files[blobKey] = true
				byDigest[r.SHA256] = data
			default:
				return model.BoardState{}, nil, model.NewError(model.CodeInvalidResource, "invalid resource kind")
			}
		}
		s.Elements[i] = el
	}
	if len(files) != len(snap.Blobs) {
		return model.BoardState{}, nil, model.NewError(model.CodeInvalidResource, "unexpected snapshot blob")
	}
	if err := newGraph(&s).validate(); err != nil {
		return model.BoardState{}, nil, err
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return model.BoardState{}, nil, invalid("cannot serialize snapshot")
	}
	if len(raw) > model.MaxSnapshotBytes {
		return model.BoardState{}, nil, model.NewError(model.CodePayloadTooLarge, "serialized snapshot exceeds size limit")
	}
	return s, byDigest, nil
}

func (e *Engine) Import(ctx context.Context, snap model.Snapshot, expected *model.Revision) (model.Revision, error) {
	next, byDigest, err := ValidateSnapshot(snap)
	if err != nil {
		return 0, err
	}
	return e.write(ctx, expected, func(s *model.BoardState, stager BlobStager) error {
		if next.Project != s.Project {
			return invalid("snapshot project does not match target board")
		}
		for sha, data := range byDigest {
			if err := stager.StageBlob(sha, data); err != nil {
				return err
			}
		}
		// Retain monotonic per-type ID high-water marks across import.
		mergedCounters := map[string]uint64{}
		for t, n := range s.Counters {
			mergedCounters[t] = n
		}
		for t, n := range next.Counters {
			if n > mergedCounters[t] {
				mergedCounters[t] = n
			}
		}
		next.Counters = mergedCounters
		next.CreatedAt = s.CreatedAt
		next.Revision = s.Revision
		*s = next
		return nil
	})
}
