package rhythm

import (
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	rhythmv1 "github.com/SpencerPergande/momentum/gen/go/momentum/rhythm/v1"
)

// defaultPageSize is ListRhythms' page size when the request asks for 0.
const defaultPageSize = 50

// pageCursor is the sort key of the last rhythm on a page: shared rhythms
// first (rank 0), then personal (rank 1), each oldest first, then by ID.
type pageCursor struct {
	Rank      int
	CreatedAt time.Time
	ID        string
}

// firstPage sorts before every rhythm.
var firstPage = pageCursor{Rank: -1, CreatedAt: time.Unix(0, 0).UTC(), ID: uuid.Nil.String()}

func kindRank(k rhythmv1.RhythmKind) int {
	if k == rhythmv1.RhythmKind_RHYTHM_KIND_SHARED {
		return 0
	}
	return 1
}

func pageCursorOf(r *rhythmRow) pageCursor {
	return pageCursor{Rank: kindRank(r.Kind), CreatedAt: r.CreatedAt, ID: r.ID}
}

// encodePageToken makes the opaque next_page_token.
func encodePageToken(c pageCursor) string {
	raw := fmt.Sprintf("v1:%d:%d:%s", c.Rank, c.CreatedAt.UnixMicro(), c.ID)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// decodePageToken reads a page_token; empty means the first page. A token
// that ListRhythms did not make is INVALID_ARGUMENT.
func decodePageToken(tok string) (pageCursor, error) {
	if tok == "" {
		return firstPage, nil
	}
	bad := invalid("page_token: not a token from ListRhythms")
	raw, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil {
		return pageCursor{}, bad
	}
	parts := strings.Split(string(raw), ":")
	if len(parts) != 4 || parts[0] != "v1" {
		return pageCursor{}, bad
	}
	rank, err := strconv.Atoi(parts[1])
	if err != nil || rank < 0 || rank > 1 {
		return pageCursor{}, bad
	}
	micros, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return pageCursor{}, bad
	}
	id, err := uuid.Parse(parts[3])
	if err != nil {
		return pageCursor{}, bad
	}
	return pageCursor{Rank: rank, CreatedAt: time.UnixMicro(micros).UTC(), ID: id.String()}, nil
}
