package main
import (
 "net/http/httptest"
 "strings"
 "testing"
 "os"
 "path/filepath"
 "time"
 "sync"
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

func TestExecution(t *testing.T){
 for _,tc:=range []struct{name,build,publish,want string; published bool}{
 {"success","exit 0","touch published","Succeeded",true},
 {"failed build","exit 1","touch published","Failed",false},
 {"timeout","sleep 10","touch published","Failed",false},
 {"publication failure","exit 0","exit 1","Unknown",false},
 }{t.Run(tc.name,func(t *testing.T){
 dir:=t.TempDir()
 s:=&Service{cfg:Config{StateDirectory:dir,Targets:map[string]Target{"example":{Directory:dir,Build:[]string{"/bin/sh","-c",tc.build},Publish:[]string{"/bin/sh","-c",tc.publish},TimeoutSeconds:1}}}}
 start:=time.Now()
 got,_:=s.run(Job{ExternalID:"test",Target:"example"})
 if got!=tc.want{t.Fatalf("got %s want %s",got,tc.want)}
 if time.Since(start)>5*time.Second{t.Fatal("timeout did not stop command promptly")}
 _,err:=os.Stat(filepath.Join(dir,"published"))
 if (err==nil)!=tc.published{t.Fatal("unexpected publication")}
 })}
}
func TestRecoveryAndLock(t *testing.T){
 dir:=t.TempDir()
 lock,e:=lockState(dir);if e!=nil{t.Fatal(e)};defer lock.Close()
 if second,e:=lockState(dir);e==nil{second.Close();t.Fatal("duplicate instance accepted")}
 s:=&Service{cfg:Config{StateDirectory:dir},jobs:[]Job{{Status:"Running"},{Status:"Queued"},{Status:"Succeeded"}}}
 if e=s.save();e!=nil{t.Fatal(e)}
 recovered:=&Service{cfg:s.cfg}
 if e=recovered.recover();e!=nil{t.Fatal(e)}
 for i,want:=range []string{"Unknown","Queued","Succeeded"}{if recovered.jobs[i].Status!=want{t.Fatal(recovered.jobs)}}
}
func TestConcurrentSubmission(t *testing.T){
 token:=strings.Repeat("a",32);t.Setenv("TEST_BUILD_TOKEN",token)
 s:=&Service{cfg:Config{StateDirectory:t.TempDir(),Targets:map[string]Target{"example":{TokenEnv:"TEST_BUILD_TOKEN"}}},wake:make(chan struct{},1)}
 var wg sync.WaitGroup
 for i:=0;i<16;i++{wg.Add(1);go func(){defer wg.Done()
 r:=httptest.NewRequest("POST","/builds",strings.NewReader(`{"target":"example","idempotencyKey":"`+strings.Repeat("b",64)+`"}`))
 r.Header.Set("Authorization","Bearer "+token)
 w:=httptest.NewRecorder();s.submit(w,r)
 if w.Code!=200 && w.Code!=202{t.Error(w.Code)}
 }()}
 wg.Wait()
 if len(s.jobs)!=1{t.Fatal("duplicate jobs")}
}
func TestStatusScope(t *testing.T){
 t.Setenv("TOKEN_A",strings.Repeat("a",32));t.Setenv("TOKEN_B",strings.Repeat("b",32))
 s:=&Service{cfg:Config{Targets:map[string]Target{"a":{TokenEnv:"TOKEN_A"},"b":{TokenEnv:"TOKEN_B"}}},jobs:[]Job{{ExternalID:"id",Target:"a",Status:"Queued"}}}
 for _,tc:=range []struct{token string;code int}{{strings.Repeat("a",32),200},{strings.Repeat("b",32),404},{"",404}}{
 r:=httptest.NewRequest("GET","/builds/id",nil);r.SetPathValue("id","id");r.Header.Set("Authorization","Bearer "+tc.token)
 w:=httptest.NewRecorder();s.status(w,r);if w.Code!=tc.code{t.Fatal(w.Code)}
 }
}
