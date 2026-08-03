package main

import("bufio";"bytes";"crypto/rand";"encoding/json";"fmt";"io";"net/http";"os";"os/exec";"slices";"strings")
type M=map[string]any
var u,k=os.Args[1],rand.Text()
func main(){
 in,out:=make(chan string),make(chan string)
 go agent(out,in,"agnt",[]any{},2)
 user(in,out)
}
func user(out chan<- string,in <-chan string){
 st,_:=os.Stdin.Stat();tty:=st.Mode()&os.ModeCharDevice!=0
 go func(){
  defer close(out)
  if !tty{
   if b,_:=io.ReadAll(os.Stdin);len(bytes.TrimSpace(b))>0{out<-string(b)}
   return
  }
  s:=bufio.NewScanner(os.Stdin)
  for s.Scan(){if len(bytes.TrimSpace(s.Bytes()))>0{out<-s.Text()}}
 }()
 if tty{fmt.Print("> ")}
 for t:=range in{
  if tty{fmt.Print("\r\033[K")}
  fmt.Println(t)
  if tty{fmt.Print("> ")}
 }
}
func agent(out chan<- string,in <-chan string,id string,h []any,l int){
 defer close(out)
 n:=0
 tools:=[]M{{"type":"custom","name":"sh"}}
 if l>0{tools=append(tools,M{"type":"custom","name":"subagent","description":"Fork this conversation into a sub-agent that shares your history. Input is a message for it. Resolves immediately with a subagent id; the answer arrives later as a user message."})}
 for{
  t,ok:=<-in;if !ok{return}
  h=append(h,M{"role":"user","content":t})
  for c:=true;c;{
   b,_:=json.Marshal(M{"model":"gpt-5.6-sol","input":h,"prompt_cache_key":k,"tools":tools})
   r,_:=http.Post(u,"application/json",bytes.NewReader(b));var x M
   json.NewDecoder(r.Body).Decode(&x);r.Body.Close()
   o:=x["output"].([]any);hs:=h;h=append(h,o...);c=false
   for _,v:=range o{m:=v.(M)
    if m["type"]=="message"{for _,w:=range m["content"].([]any){switch y:=w.(M);y["type"]{
     case "output_text":out<-y["text"].(string)
     case "refusal":out<-y["refusal"].(string)
    }};continue}
    if m["type"]!="custom_tool_call"{continue}
    c=true;d:=""
    if m["name"]=="subagent"{
     n++;sid:=fmt.Sprintf("%s_%d",id,n)
     sub:=make(chan string,1);sub<-m["input"].(string);close(sub)
     res:=make(chan string);go agent(res,sub,sid,slices.Clone(hs),l-1)
     sa:=make(chan string)
     go func(){defer close(sa);var ts []string;for t:=range res{ts=append(ts,t)};sa<-fmt.Sprintf("subagent %s answered:\n%s",sid,strings.Join(ts,"\n\n"))}()
     in=merge2(in,sa);d="subagent running with id "+sid
    }else{p:=exec.Command("/bin/sh","-c",m["input"].(string));q,_:=p.CombinedOutput();d=fmt.Sprintf("exit %d\n%s",p.ProcessState.ExitCode(),q)}
    h=append(h,M{"type":"custom_tool_call_output","call_id":m["call_id"],"output":d})
   }
  }
 }
}
func merge2(a,b <-chan string)<-chan string{
 out:=make(chan string)
 go func(){
  defer close(out)
  for a!=nil||b!=nil{select{
  case v,ok:=<-a:if !ok{a=nil;continue};out<-v
  case v,ok:=<-b:if !ok{b=nil;continue};out<-v
  }}
 }()
 return out
}
