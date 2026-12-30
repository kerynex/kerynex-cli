package service

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"connectrpc.com/connect"
	"github.com/kerynex/kerynex-cli/internal/net"
	"github.com/kerynex/kerynex-cli/internal/store"
	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	sharedv1 "github.com/kerynex/kerynex-proto/gen/go/shared/v1"
)

// GroupService handles group-related RPC calls and local Store operations.
type GroupService struct {
	rpc *net.RPCClient
	db  *store.Store
}

// NewGroupService creates a GroupService with the given dependencies.
func NewGroupService(rpc *net.RPCClient, db *store.Store) *GroupService {
	return &GroupService{rpc: rpc, db: db}
}

// SetDB replaces the database (used when switching accounts).
func (g *GroupService) SetDB(db *store.Store) { g.db = db }

// CreateGroup creates a new group and caches the group info locally.
func (g *GroupService) CreateGroup(ctx context.Context, name string, memberIDs []int32) (*sharedv1.GroupInfo, error) {
	resp, err := g.rpc.Group.CreateGroup(ctx, connect.NewRequest(&apiv1.CreateGroupRequest{
		Name:      name,
		MemberIds: memberIDs,
	}))
	if err != nil {
		return nil, fmt.Errorf("create group: %w", err)
	}
	info := resp.Msg.GetGroup()
	if err := g.db.UpsertGroupCache(ctx, &store.GroupCache{
		GroupID:     info.GetGroupId(),
		Name:        info.GetName(),
		AvatarURL:   info.GetAvatarUrl(),
		Description: info.GetDescription(),
		OwnerID:     info.GetOwnerId(),
		Status:      store.GroupLocalStatus(info.GetStatus()),
		UpdatedAt:   time.Now().UnixMilli(),
	}); err != nil {
		slog.Warn("cache created group", "error", err, "group_id", info.GetGroupId())
	}
	return info, nil
}

// GetGroupInfo fetches group info from the server and caches it locally.
func (g *GroupService) GetGroupInfo(ctx context.Context, groupID int32) (*sharedv1.GroupInfo, error) {
	resp, err := g.rpc.Group.GetGroupInfo(ctx, connect.NewRequest(&apiv1.GetGroupInfoRequest{
		GroupId: groupID,
	}))
	if err != nil {
		return nil, fmt.Errorf("get group info: %w", err)
	}
	info := resp.Msg.GetGroup()
	if err := g.db.UpsertGroupCache(ctx, &store.GroupCache{
		GroupID:     info.GetGroupId(),
		Name:        info.GetName(),
		AvatarURL:   info.GetAvatarUrl(),
		Description: info.GetDescription(),
		OwnerID:     info.GetOwnerId(),
		Status:      store.GroupLocalStatus(info.GetStatus()),
		UpdatedAt:   time.Now().UnixMilli(),
	}); err != nil {
		slog.Warn("cache group info", "error", err, "group_id", groupID)
	}
	return info, nil
}

// ListMembers fetches group members via GetGroupInfo and caches them locally.
func (g *GroupService) ListMembers(ctx context.Context, groupID int32) ([]*sharedv1.MemberInfo, []*sharedv1.UserInfo, error) {
	resp, err := g.rpc.Group.GetGroupInfo(ctx, connect.NewRequest(&apiv1.GetGroupInfoRequest{
		GroupId: groupID,
	}))
	if err != nil {
		return nil, nil, fmt.Errorf("get group info (members): %w", err)
	}
	members := resp.Msg.GetMembers()
	users := resp.Msg.GetUsers()

	// Cache members locally.
	now := time.Now().UnixMilli()
	for _, mi := range members {
		if err := g.db.UpsertGroupMember(ctx, &store.GroupMemberCache{
			GroupID:  groupID,
			UserID:   mi.GetUserId(),
			Role:     int(mi.GetRole()),
			JoinedAt: mi.GetJoinedAt(),
			CachedAt: now,
		}); err != nil {
			slog.Warn("cache group member", "error", err, "group_id", groupID, "user_id", mi.GetUserId())
		}
	}
	return members, users, nil
}

// InviteMembers invites users to a group.
func (g *GroupService) InviteMembers(ctx context.Context, groupID int32, userIDs []int32) error {
	_, err := g.rpc.Group.InviteMembers(ctx, connect.NewRequest(&apiv1.InviteMembersRequest{
		GroupId:   groupID,
		MemberIds: userIDs,
	}))
	if err != nil {
		return fmt.Errorf("invite members: %w", err)
	}
	return nil
}

// LeaveGroup leaves a group via RPC and removes the local group record.
func (g *GroupService) LeaveGroup(ctx context.Context, groupID int32) error {
	_, err := g.rpc.Group.LeaveGroup(ctx, connect.NewRequest(&apiv1.LeaveGroupRequest{
		GroupId: groupID,
	}))
	if err != nil {
		return fmt.Errorf("leave group: %w", err)
	}
	if err := g.db.DeleteGroup(ctx, groupID); err != nil {
		return fmt.Errorf("delete group locally: %w", err)
	}
	return nil
}

// DissolveGroup dissolves a group via RPC.
func (g *GroupService) DissolveGroup(ctx context.Context, groupID int32) error {
	_, err := g.rpc.Group.DissolveGroup(ctx, connect.NewRequest(&apiv1.DissolveGroupRequest{
		GroupId: groupID,
	}))
	if err != nil {
		return fmt.Errorf("dissolve group: %w", err)
	}
	return g.db.DeleteGroup(ctx, groupID)
}

// RemoveMember removes a member from a group via RPC.
func (g *GroupService) RemoveMember(ctx context.Context, groupID int32, userID int32) error {
	_, err := g.rpc.Group.RemoveMember(ctx, connect.NewRequest(&apiv1.RemoveMemberRequest{
		GroupId:  groupID,
		TargetId: userID,
	}))
	if err != nil {
		return fmt.Errorf("remove member: %w", err)
	}
	return nil
}
