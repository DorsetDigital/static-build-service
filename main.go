package main

import (
 "context"
 "crypto/rand"
 "crypto/subtle"
 "encoding/hex"
 "encoding/json"
 "errors"
 "fmt"
 "io"
 "log"
 "net"
 "net/http"
 "os"
 "os/exec"
 "path/filepath"
 "strings"
 "sync"
 "syscall"
 "time"
)

type Target struct {
 TokenEnv string
 Directory string
 Build, Publish []string
 TimeoutSeconds int
}
type Config struct {
 Listen, StateDirectory string
 Targets map[string]Target
}
type Job struct {
 ExternalID string `json:"externalId"`
 Target string `json:"target"`
 Key string `json:"idempotencyKey"`
 Status string `json:"status"`
 Message string `json:"message"`
}
type Service struct {
 cfg Config
 mu sync.Mutex
 jobs []Job
 wake chan struct{}
}
func loadConfig(path string) (Config,error) {
 var c Config
 f,e:=os.Open(path); if e!=nil{return c,e}; defer f.Close()
 d:=json.NewDecoder(f); d.DisallowUnknownFields()
 if e=d.Decode(&c);e!=nil{return c,fmt.Errorf("decode configuration: %w",e)}
 if d.Decode(new(any))!=io.EOF{return c,errors.New("configuration must contain exactly one JSON object")}
 if c.Listen==""{return c,errors.New("Listen is required")}
 if !filepath.IsAbs(c.StateDirectory){return c,errors.New("StateDirectory must be absolute")}
 if len(c.Targets)==0{return c,errors.New("at least one target is required")}
 for name,t:=range c.Targets {
 if name==""{return c,errors.New("target name must not be empty")}
 if t.TokenEnv=="" || strings.ContainsAny(t.TokenEnv,"=\x00"){return c,fmt.Errorf("target %q: invalid TokenEnv",name)}
 if len(os.Getenv(t.TokenEnv))<32{return c,fmt.Errorf("target %q: token environment variable must contain at least 32 bytes",name)}
 if !filepath.IsAbs(t.Directory){return c,fmt.Errorf("target %q: Directory must be absolute",name)}
 if len(t.Build)==0 || !filepath.IsAbs(t.Build[0]){return c,fmt.Errorf("target %q: Build requires an absolute executable path",name)}
 if len(t.Publish)==0 || !filepath.IsAbs(t.Publish[0]){return c,fmt.Errorf("target %q: Publish requires an absolute executable path",name)}
 if t.TimeoutSeconds<=0 || t.TimeoutSeconds>86400{return c,fmt.Errorf("target %q: TimeoutSeconds must be between 1 and 86400",name)}
 }
 return c,nil
}
func (s *Service) save() error {
 b,e:=json.Marshal(s.jobs);if e!=nil{return e}
 f,e:=os.CreateTemp(s.cfg.StateDirectory,"jobs-");if e!=nil{return e}
 defer os.Remove(f.Name())
 if _,e=f.Write(b);e!=nil{f.Close();return e}
 if e=f.Sync();e!=nil{f.Close();return e}
 if e=f.Close();e!=nil{return e}
 if e=os.Rename(f.Name(),filepath.Join(s.cfg.StateDirectory,"jobs.json"));e!=nil{return e}
 dir,e:=os.Open(s.cfg.StateDirectory);if e!=nil{return e};defer dir.Close();return dir.Sync()
}
func (s *Service) auth(r *http.Request,target string) bool {
 t,ok:=s.cfg.Targets[target]; if !ok{return false}
 token:=os.Getenv(t.TokenEnv)
 return len(token)>=32 && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")),[]byte("Bearer "+token))==1
}
func respond(w http.ResponseWriter,code int,v any) {
 w.Header().Set("Content-Type","application/json")
 w.Header().Set("Cache-Control","no-store")
 w.WriteHeader(code); _=json.NewEncoder(w).Encode(v)
}
func (s *Service) submit(w http.ResponseWriter,r *http.Request) {
 var req struct {Target string `json:"target"`; Key string `json:"idempotencyKey"`}
 d:=json.NewDecoder(http.MaxBytesReader(w,r.Body,4096));d.DisallowUnknownFields()
 if d.Decode(&req)!=nil || d.Decode(new(any))!=io.EOF || len(req.Key)!=64 {http.Error(w,"invalid request",400);return}
 if _,e:=hex.DecodeString(req.Key);e!=nil{http.Error(w,"invalid key",400);return}
 if !s.auth(r,req.Target){http.Error(w,"unauthorized",401);return}
 s.mu.Lock();defer s.mu.Unlock()
 for _,j:=range s.jobs {if j.Target==req.Target && j.Key==req.Key{respond(w,200,j);return}}
 var id [16]byte
 if _,e:=rand.Read(id[:]);e!=nil{http.Error(w,"unavailable",503);return}
 j:=Job{hex.EncodeToString(id[:]),req.Target,req.Key,"Queued","Build queued"}
 s.jobs=append(s.jobs,j)
 if e:=s.save();e!=nil{log.Fatal("state persistence failed: ",e)}
 select{case s.wake<-struct{}{}:default:}
 log.Printf("job %s accepted",j.ExternalID)
 respond(w,202,j)
}
func (s *Service) status(w http.ResponseWriter,r *http.Request) {
 s.mu.Lock();defer s.mu.Unlock()
 for _,j:=range s.jobs{if j.ExternalID==r.PathValue("id") && s.auth(r,j.Target){respond(w,200,j);return}}
 http.NotFound(w,r)
}
func (s *Service) run(j Job) (string,string) {
 t,ok:=s.cfg.Targets[j.Target];if !ok{return "Failed","Target unavailable"}
 f,e:=os.OpenFile(filepath.Join(s.cfg.StateDirectory,j.ExternalID+".log"),os.O_CREATE|os.O_EXCL|os.O_WRONLY,0600)
 if e!=nil{return "Failed","Cannot create build log"};defer f.Close()
 phaseLog:=log.New(f,"",log.LstdFlags|log.LUTC)
 ctx,cancel:=context.WithTimeout(context.Background(),time.Duration(t.TimeoutSeconds)*time.Second);defer cancel()
 for phase,args:=range [][]string{t.Build,t.Publish}{
 if ctx.Err()!=nil{return "Failed","Execution timed out"}
 phaseName:=[]string{"build","publication"}[phase]
 phaseLog.Printf("Starting %s",phaseName)
 cmd:=exec.CommandContext(ctx,args[0],args[1:]...)
 cmd.Dir=t.Directory;cmd.Stdout=f;cmd.Stderr=f
 cmd.SysProcAttr=&syscall.SysProcAttr{Setpgid:true}
 cmd.Cancel=func() error { e:=syscall.Kill(-cmd.Process.Pid,syscall.SIGKILL);if e==syscall.ESRCH{return os.ErrProcessDone};return e }
 cmd.WaitDelay=5*time.Second
 cmd.Env=[]string{}
 // Do not inherit API credentials.
 for _,v:=range os.Environ(){keep:=true;for _,target:=range s.cfg.Targets{if strings.HasPrefix(v,target.TokenEnv+"="){keep=false}};if keep{cmd.Env=append(cmd.Env,v)}}
 if e:=cmd.Run();e!=nil{phaseLog.Printf("%s failed: %v",phaseName,e);if phase==1{return "Unknown","Publication outcome uncertain; inspect local log"};return "Failed","Build failed; inspect local log"}
 if ctx.Err()!=nil{if phase==1{return "Unknown","Publication timed out"};return "Failed","Build timed out"}
 phaseLog.Printf("Completed %s",phaseName)
 }
 return "Succeeded","Build and publication completed"
}
func (s *Service) worker(){
 for range s.wake{
 for {
 s.mu.Lock()
 i:=-1;for k,j:=range s.jobs{if j.Status=="Queued"{i=k;break}}
 if i<0{s.mu.Unlock();break}
 s.jobs[i].Status="Running";s.jobs[i].Message="Executing build"
 if e:=s.save();e!=nil{log.Fatal(e)}
 j:=s.jobs[i];s.mu.Unlock()
 log.Printf("job %s running",j.ExternalID)
 status,message:=s.run(j)
 s.mu.Lock();s.jobs[i].Status=status;s.jobs[i].Message=message
 if e:=s.save();e!=nil{log.Fatal(e)};s.mu.Unlock()
 log.Printf("job %s completed: %s",j.ExternalID,status)
 }
 }
}
func lockState(dir string)(*os.File,error){
 f,e:=os.OpenFile(filepath.Join(dir,"service.lock"),os.O_CREATE|os.O_RDWR,0600);if e!=nil{return nil,e}
 if e=syscall.Flock(int(f.Fd()),syscall.LOCK_EX|syscall.LOCK_NB);e!=nil{f.Close();return nil,e};return f,nil
}
func (s *Service) recover() error {
 b,e:=os.ReadFile(filepath.Join(s.cfg.StateDirectory,"jobs.json"))
 if e==nil{if e=json.Unmarshal(b,&s.jobs);e!=nil{return e}}else if !os.IsNotExist(e){return e}
 for i:=range s.jobs{if s.jobs[i].Status=="Running"{s.jobs[i].Status="Unknown";s.jobs[i].Message="Interrupted execution; verify before retry"}}
 return s.save()
}
func main(){
 c,e:=loadConfig(os.Getenv("STATIC_BUILD_CONFIG"));if e!=nil{log.Fatal(e)}
 if e=os.MkdirAll(c.StateDirectory,0700);e!=nil{log.Fatal(e)}
 lock,e:=lockState(c.StateDirectory);if e!=nil{log.Fatal(e)};defer lock.Close()
 s:=&Service{cfg:c,wake:make(chan struct{},1)}
 if e=s.recover();e!=nil{log.Fatal(e)}
 mux:=http.NewServeMux();mux.HandleFunc("POST /builds",s.submit);mux.HandleFunc("GET /builds/{id}",s.status)
 server:=&http.Server{Addr:c.Listen,Handler:mux,ReadHeaderTimeout:5*time.Second,ReadTimeout:10*time.Second,WriteTimeout:10*time.Second,IdleTimeout:30*time.Second}
 listener,e:=net.Listen("tcp",c.Listen);if e!=nil{log.Fatal(e)}
 go s.worker();s.wake<-struct{}{}
 log.Printf("build service listening on %s with %d configured targets",listener.Addr(),len(c.Targets))
 log.Fatal(server.Serve(listener))
}
