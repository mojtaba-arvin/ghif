package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthAndReadiness(t *testing.T){
	r:=NewReadiness();h:=NewHandler(r)
	for _,tc:=range []struct{path string;want int}{{"/healthz",http.StatusOK},{"/readyz",http.StatusServiceUnavailable}}{
		res:=httptest.NewRecorder();h.ServeHTTP(res,httptest.NewRequest(http.MethodGet,tc.path,nil));if res.Code!=tc.want{t.Fatalf("%s: got %d want %d",tc.path,res.Code,tc.want)}
	}
	r.SetReady(true)
	res:=httptest.NewRecorder();h.ServeHTTP(res,httptest.NewRequest(http.MethodGet,"/readyz",nil));if res.Code!=http.StatusOK{t.Fatalf("ready: got %d",res.Code)}
}
func TestReadinessChecksConfiguredDependencies(t *testing.T){
	r:=NewReadiness();r.SetReady(true);r.AddCheck(func(context.Context)error{return errors.New("database unavailable")})
	if r.IsReady(context.Background()){t.Fatal("readiness must fail when a configured dependency fails")}
}
