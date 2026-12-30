package store

import (
	"math"
	"testing"
)

func TestMakePrivateConversationID(t *testing.T) {
	tests := []struct {
		name string
		a, b int32
		want int64
	}{
		{
			name: "a < b",
			a:    1, b: 2,
			want: int64(2)<<32 | int64(1),
		},
		{
			name: "a > b",
			a:    5, b: 3,
			want: int64(5)<<32 | int64(3),
		},
		{
			name: "same user IDs",
			a:    7, b: 7,
			want: int64(7)<<32 | int64(7),
		},
		{
			name: "one is 1",
			a:    1, b: 100,
			want: int64(100)<<32 | int64(1),
		},
		{
			name: "max int32 values",
			a:    math.MaxInt32, b: math.MaxInt32 - 1,
			want: int64(math.MaxInt32)<<32 | int64(math.MaxInt32-1),
		},
		{
			name: "one is zero",
			a:    0, b: 5,
			want: int64(5)<<32 | int64(0),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := MakePrivateConversationID(tt.a, tt.b)
			if got != tt.want {
				t.Errorf("MakePrivateConversationID(%d, %d) = %d, want %d", tt.a, tt.b, got, tt.want)
			}
		})
	}
}

func TestMakePrivateConversationIDCommutativity(t *testing.T) {
	pairs := [][2]int32{
		{1, 2},
		{100, 50},
		{0, 1},
		{math.MaxInt32, 1},
		{42, 42},
	}

	for _, p := range pairs {
		ab := MakePrivateConversationID(p[0], p[1])
		ba := MakePrivateConversationID(p[1], p[0])
		if ab != ba {
			t.Errorf("commutativity violated: Make(%d,%d)=%d != Make(%d,%d)=%d",
				p[0], p[1], ab, p[1], p[0], ba)
		}
	}
}

func TestMakeGroupConversationID(t *testing.T) {
	tests := []struct {
		name    string
		groupID int32
		want    int64
	}{
		{name: "small group ID", groupID: 1, want: 1},
		{name: "large group ID", groupID: 999999, want: 999999},
		{name: "max int32", groupID: math.MaxInt32, want: int64(math.MaxInt32)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := MakeGroupConversationID(tt.groupID)
			if got != tt.want {
				t.Errorf("MakeGroupConversationID(%d) = %d, want %d", tt.groupID, got, tt.want)
			}
		})
	}
}

func TestParseConversationID(t *testing.T) {
	tests := []struct {
		name     string
		id       int64
		wantType ConversationType
		wantA    int32
		wantB    int32
	}{
		{
			name:     "group conversation",
			id:       int64(42),
			wantType: ConversationTypeGroup,
			wantA:    42,
			wantB:    0,
		},
		{
			name:     "private conversation",
			id:       int64(10)<<32 | int64(5),
			wantType: ConversationTypePrivate,
			wantA:    10,
			wantB:    5,
		},
		{
			name:     "group with max int32",
			id:       int64(math.MaxInt32),
			wantType: ConversationTypeGroup,
			wantA:    math.MaxInt32,
			wantB:    0,
		},
		{
			name:     "private with max int32 pair",
			id:       int64(math.MaxInt32)<<32 | int64(math.MaxInt32-1),
			wantType: ConversationTypePrivate,
			wantA:    math.MaxInt32,
			wantB:    math.MaxInt32 - 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotType, gotA, gotB := ParseConversationID(tt.id)
			if gotType != tt.wantType || gotA != tt.wantA || gotB != tt.wantB {
				t.Errorf("ParseConversationID(%d) = (%d, %d, %d), want (%d, %d, %d)",
					tt.id, gotType, gotA, gotB, tt.wantType, tt.wantA, tt.wantB)
			}
		})
	}
}

func TestPrivateRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		a, b int32
	}{
		{name: "ordered pair", a: 3, b: 7},
		{name: "reversed pair", a: 100, b: 1},
		{name: "equal IDs", a: 42, b: 42},
		{name: "max int32", a: math.MaxInt32, b: 1},
		{name: "adjacent values", a: 1000, b: 1001},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id := MakePrivateConversationID(tt.a, tt.b)
			gotType, gotHi, gotLo := ParseConversationID(id)

			if gotType != ConversationTypePrivate {
				t.Fatalf("expected PRIVATE, got %d", gotType)
			}

			wantHi, wantLo := tt.a, tt.b
			if wantLo > wantHi {
				wantHi, wantLo = wantLo, wantHi
			}
			if gotHi != wantHi || gotLo != wantLo {
				t.Errorf("round-trip failed: Make(%d,%d) -> Parse -> (%d,%d), want (%d,%d)",
					tt.a, tt.b, gotHi, gotLo, wantHi, wantLo)
			}
		})
	}
}

func TestGroupRoundTrip(t *testing.T) {
	tests := []struct {
		name    string
		groupID int32
	}{
		{name: "small ID", groupID: 1},
		{name: "medium ID", groupID: 50000},
		{name: "max int32", groupID: math.MaxInt32},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id := MakeGroupConversationID(tt.groupID)
			gotType, gotGroupID, gotZero := ParseConversationID(id)

			if gotType != ConversationTypeGroup {
				t.Fatalf("expected GROUP, got %d", gotType)
			}
			if gotGroupID != tt.groupID {
				t.Errorf("round-trip failed: MakeGroup(%d) -> Parse -> %d", tt.groupID, gotGroupID)
			}
			if gotZero != 0 {
				t.Errorf("expected second return value 0, got %d", gotZero)
			}
		})
	}
}
