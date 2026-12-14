package main
import (
 "net/http/httptest"
 "strings"
 "testing"
)
func TestSubmit(t *testing.T){
 token:=strings.Repeat("a",32)
 t.Setenv("TEST_BUILD_TOKEN",token)
 s:=&Service{cfg:Config{StateDirectory:t.TempDir(),Targets:map[string]Target{"example":{TokenEnv:"TEST_BUILD_TOKEN"}}},wake:make(chan struct{},1)}
 body:=`{"target":"example","idempotencyKey":"`+strings.Repeat("b",64)+`"}`
 submit:=func(auth string)int{
 r:=httptest.NewRequest("POST","/builds",strings.NewReader(body))
 r.Header.Set("Authorization",auth)
 w:=httptest.NewRecorder();s.submit(w,r);return w.Code
 }
 if got:=submit("");got!=401{t.Fatal(got)}
 if got:=submit("Bearer "+token);got!=202{t.Fatal(got)}
 if got:=submit("Bearer "+token);got!=200{t.Fatal(got)}
 if len(s.jobs)!=1{t.Fatal("duplicate job")}
}
