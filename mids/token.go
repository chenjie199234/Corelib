package mids

import (
	"context"
	"encoding/json/v2"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/chenjie199234/Corelib/secure"
)

type Token struct {
	Puber     string `json:"p"`
	DeployEnv string `json:"d_env"` //deploy location,example: ali-xxx,aws-xxx
	RunEnv    string `json:"r_env"` //example: test,dev,prod...
	UserID    string `json:"u"`
	BindIP    string `json:"ip"` //if this is not empty,this token can only be used on this ip
	Data      string `json:"d"`
	Start     uint64 `json:"s"` //timestamp,unit is second
	End       uint64 `json:"e"` //timestamp,unit is second
}

var tokensecret atomic.Value

func init() {
	tokensecret.Store("")
}
func UpdateTokenConfig(secret string) {
	tokensecret.Store(secret)
}

// return empty means make token failed
// put the return data in web's Token header or metadata's Token field
// if bindip is not empty,this token can only be used on this ip
func MakeToken(ctx context.Context, puber, deployenv, runenv, userid, bindip, data string, expire time.Duration) string {
	start := time.Now()
	end := start.Add(expire)
	t, _ := json.Marshal(&Token{
		Puber:     puber,
		DeployEnv: deployenv,
		RunEnv:    runenv,
		UserID:    userid,
		BindIP:    bindip,
		Data:      data,
		Start:     uint64(start.Unix()),
		End:       uint64(end.Unix()),
	})
	tokenstr, e := secure.AesEncrypt(tokensecret.Load().(string), t)
	if e != nil {
		slog.ErrorContext(ctx, "[token.make] failed", slog.String("error", e.Error()))
		return ""
	}
	return tokenstr
}

// ip will be used only when the token's BindIP field is not empty
func VerifyToken(ctx context.Context, ip, tokenstr string) *Token {
	plaintext, e := secure.AesDecrypt(tokensecret.Load().(string), tokenstr)
	if e != nil {
		return nil
	}
	t := &Token{}
	if e := json.Unmarshal(plaintext, t); e != nil {
		return nil
	}
	if t.BindIP != "" && t.BindIP != ip {
		return nil
	}
	now := uint64(time.Now().Unix())
	if t.Start > now || t.End <= now {
		return nil
	}
	return t
}
