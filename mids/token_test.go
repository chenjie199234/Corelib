package mids

import (
	"context"
	"testing"
	"time"
)

func Test_Token(t *testing.T) {
	userid := "userid1"
	data := "dajsldjlashdohasobncasbjkdhaosjdoasjdoiajsodjnlajsnckjbakjsdashdjkasdoqhwofhbihdbvisadofjaoasdjlasjdlajsldjoaisjdoajsodijasdjlaksjdlkajsldjlaksjdlaslsdlaksjdlajsldjalsjdlasjdlajlsdjalsjdlasjdlasjdlkasjldkajsldkjalskdjlkjdlsjdoas"
	UpdateTokenConfig("123")
	tokenstr := MakeToken(context.Background(), "corelib", "ali", "test", userid, "123", data, time.Second)
	if tokenstr == "" {
		t.Fatal("should make token success")
	}
	if VerifyToken(context.Background(), "124", tokenstr) != nil {
		t.Fatal("should verify token failed")
	}
	token := VerifyToken(context.Background(), "123", tokenstr)
	if token == nil {
		t.Fatal("should verify token success")
	}
	if token.UserID != userid {
		t.Fatal("data broken")
	}
	if token.Data != data {
		t.Fatal("data broken")
	}
	UpdateTokenConfig("abc")
	token = VerifyToken(context.Background(), "123", tokenstr)
	if token != nil {
		t.Fatal("should not verify token success")
	}
	UpdateTokenConfig("123")
	time.Sleep(time.Second * 2)
	token = VerifyToken(context.Background(), "123", tokenstr)
	if token != nil {
		t.Fatal("should not verify token success")
	}
}
