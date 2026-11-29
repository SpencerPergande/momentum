package identity

import (
	"context"
	"errors"
	"fmt"
	"time"
	// Embedded zone data, so time zone checks work in the minimal image,
	// which has no /usr/share/zoneinfo.
	_ "time/tzdata"

	"buf.build/go/protovalidate"
	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
)

// ValidateTimeZone reports an error unless name is an IANA time zone name
// that time.LoadLocation knows. "Local" is refused: it means the server's
// zone, not a real name.
func ValidateTimeZone(name string) error {
	if name == "" || name == "Local" {
		return fmt.Errorf("unknown time zone %q", name)
	}
	if _, err := time.LoadLocation(name); err != nil {
		return fmt.Errorf("unknown time zone %q", name)
	}
	return nil
}

func invalidTimeZone(name string) error {
	return connect.NewError(connect.CodeInvalidArgument, ValidateTimeZone(name))
}

// ValidationInterceptor checks every request message against its
// protovalidate rules and answers INVALID_ARGUMENT when one fails.
type ValidationInterceptor struct{}

// WrapUnary implements connect.Interceptor.
func (ValidationInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		if !req.Spec().IsClient {
			if m, ok := req.Any().(proto.Message); ok {
				if err := protovalidate.Validate(m); err != nil {
					var ve *protovalidate.ValidationError
					if errors.As(err, &ve) {
						return nil, connect.NewError(connect.CodeInvalidArgument, err)
					}
					return nil, connect.NewError(connect.CodeInternal, errors.New("request validation failed"))
				}
			}
		}
		return next(ctx, req)
	}
}

// WrapStreamingClient implements connect.Interceptor.
func (ValidationInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

// WrapStreamingHandler implements connect.Interceptor. identity has no
// streaming RPCs.
func (ValidationInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}
