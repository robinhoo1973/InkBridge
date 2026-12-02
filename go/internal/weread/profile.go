package weread

import (
	"fmt"
	"net/url"
)

// UserProfile is the current account's public web profile.
type UserProfile struct {
	VID    string
	Name   string
	Avatar string
}

// Profile fetches the current user from /web/user?userVid=... .
func (s *Session) Profile() (*UserProfile, error) {
	vid := s.SelfVID()
	if vid == "" {
		return nil, fmt.Errorf("无法确定微信读书用户 ID")
	}
	rawURL := s.base() + "/web/user?userVid=" + url.QueryEscape(vid)
	obj, err := s.RequestJSON(rawURL, nil, s.base()+"/", true)
	if err != nil {
		return nil, err
	}
	root, _ := obj.(map[string]any)
	if err := publicAPIError(root); err != nil {
		return nil, err
	}
	name := textField(root["name"], root["nickName"], root["nickname"])
	avatar := textField(root["avatar"])
	if name == "" && avatar == "" {
		return nil, fmt.Errorf("微信读书用户信息为空")
	}
	return &UserProfile{VID: idField(root["userVid"]), Name: name, Avatar: avatar}, nil
}
