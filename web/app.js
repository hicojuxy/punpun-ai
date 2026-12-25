'use strict'
const $=s=>document.querySelector(s), all=s=>[...document.querySelectorAll(s)]
const icons={plus:'M12 4v16M4 12h16',right:'M4 12h16m-6-6 6 6-6 6',up:'M12 20V4m-6 6 6-6 6 6',
 chat:'M4 18V7q0-4 4-4h8q5 0 5 5v5q0 5-5 5H9l-5 3Z M8 9h9M8 13h5',
 box:'M3 7l9-4 9 4v10l-9 4-9-4ZM3 7l9 4 9-4M12 11v10',
 pulse:'M2 12h5l3-9 4 18 3-9h5',
 chip:'M5 5H19V19H5ZM9 9H15V15H9ZM9 2v3m6-3v3m-6 14v3m6-3v3M2 9h3m-3 6h3m14-6h3m-3 6h3',
 cube:'M3 7 12 3l9 4-9 4-9-4Zm0 5 9 4 9-4M3 17l9 4 9-4',
 screen:'M3 4h18v13H3zM9 21h6m-3-4v4',plug:'m13 7 4 4m-9 2 3 3m-7 4 4-4M18 2l-4 4m8 0-4 4M7 11l6 6m-8-4q-3 4 2 6 3 1 5-2M12 5l7 7'}
for(const i of all('i[data-icon]'))i.innerHTML=`<svg viewBox="0 0 24 24"><path d="${icons[i.dataset.icon]}"/></svg>`
const presets={ollama:11434,studio:1234,vllm:8000,sglang:30000,mlx:8080,compatible:8080}
let A, state, type='native', running='', page='models', timer, records=[], current=null, chats=[], history=[]
function toast(text){
 const t=$('#toast')
 t.textContent=String(text);t.style.display='block';clearTimeout(timer);timer=setTimeout(()=>t.style.display='none',4700)
}
function write(node,tag,value,cls=''){
 const x=document.createElement(tag);x.textContent=value;x.className=cls;node.append(x);return x
}
function show(next){
 page=next
 for(const n of all('.page'))n.hidden=n.id!==next
 for(const b of all('nav button'))b.classList.toggle('active',b.dataset.page===next)
 $('#title').textContent={chat:'对话',models:'模型与服务',speed:'性能测试'}[page]
 if(page==='chat')renderChat()
}
const provider=()=>type==='other'?$('#provider').value:type
function nativeName(){
 return state?.Files.Model?.split(/[\\/]/).at(-1)||'本地模型'
}
function switchType(next){
 type=next
 for(const b of all('[data-type]')) b.classList.toggle('chosen',b.dataset.type===type)
 $('#native').hidden=type!=='native'
 $('#external').hidden=type==='native'
 $('#other').hidden=type!=='other'
 $('#typeInfo').textContent=type==='native'?'直接管理进程':'只连接 127.0.0.1 或 localhost'
 $('#url').value=`http://127.0.0.1:${presets[provider()]||8080}/v1`
 $('#ids').replaceChildren()
 $('#help').textContent=type==='ollama'?'先启动 Ollama。本客户端使用原生流式聊天接口。':'请先在对应软件启动本机服务并加载对话模型，再点击「读取模型」。'
 $('#hint').textContent=type==='native'?'首次使用可安装引擎和小型测试模型。':'断开连接不会关闭独立运行的服务。'
}
function setBusy(task){
 running=task
 const ready=state?.Ready
 for(const c of all('#models .panel button,#models .panel select,#models .panel input,#reset'))c.disabled=!!task||ready
 $('#start').disabled=!!task&&!['connecting','downloading'].includes(task)
 $('#start').textContent=task==='connecting'?'取消加载':task==='downloading'?'取消下载':ready?'断开连接':type==='native'?'加载模型':'连接服务'
 $('#send').disabled=!!task&&task!=='chat'
 $('#send').textContent=task==='chat'?'停止生成':'发送 ↑'
 $('#run').disabled=!!task&&task!=='bench'
 $('#run').textContent=task==='bench'?'取消测试':'开始测试'
 $('#new').disabled=!!task
}
async function update(){
 state=await A.State()
 const ready=state.Ready
 $('#badge').classList.toggle('live',ready)
 $('#badge span').textContent=ready?'已连接':'尚未连接'
 $('#os').textContent=({darwin:'macOS',windows:'Windows',linux:'Linux'}[state.OS]||state.OS)+' · '+(state.Arch==='amd64'?'x64':state.Arch)
 $('#engine').textContent=state.Files.Engine||'选择 llama-server 可执行文件'
 $('#model').textContent=state.Files.Model||'选择一个 .gguf 文件'
 const name=ready?(state.Active.Provider==='native'?nativeName():state.Active.ModelID):'本机工作区'
 $('#sub').textContent=name
 $('#run-name').textContent=ready?name:'请先连接模型'
 const h=state.Hardware
 $('#hardware').textContent=!ready?'前往「模型与服务」，加载本地模型或接入推理服务。':h.Backend==='external'?'外部服务负责设备分配，客户端不推断 GPU 类型。':(h.Device||h.Backend)+(h.Offloaded>=0?` · GPU 层 ${h.Offloaded}/${h.Layers}`:' · 引擎未返回分层信息')
 $('#hint').textContent=ready?$('#hardware').textContent:type==='native'?'首次使用可安装引擎和小型测试模型。':'服务端负责启动和卸载模型。'
 setBusy('')
}
async function action(kind,fn){
 if(running)return
 setBusy(kind)
 try{await fn()}catch(ex){toast(ex.message||ex)}finally{await update()}
}
function config(){
 return {Provider:provider(),Endpoint:$('#url').value,ModelID:$('#ids').value,Backend:$('#backend').value,Context:Number($('#ctx').value),Cache:$('#cache').value,Threads:Number($('#threads').value),Experts:Number($('#experts').value)}
}
async function scan(){
 const devices=await A.Devices(),sel=$('#backend')
 sel.options.length=2
 for(const line of devices)sel.add(new Option(line,line.split(':')[0]))
 toast(devices.length?`检测到 ${devices.length} 个加速设备，请在计算设备中选择`:'未检测到可用的加速设备，可选择 CPU')
}
function confirmDownload(engine){
 const d=$('#confirm')
 d.querySelector('h2').textContent=engine?'安装 llama.cpp 推理引擎':'下载小型测试模型'
 const cpu=$('#backend').value==='cpu'
 d.querySelector('p').textContent=engine?'从 ggml-org 的 GitHub Releases 下载 b12973，进行 SHA-256 校验后解压到本机应用目录。\n当前选择：'+(state.OS==='darwin'?'Mac 原生引擎':cpu?'CPU 引擎':'Vulkan 引擎（需要显卡驱动）')+'。如需 CUDA，可手动选择支持 CUDA 的引擎。':'从 Hugging Face 下载 SmolLM2 135M Instruct Q4_K_M，约 105 MB。仅供测试流程，建议使用英文。不会下载你的个人模型。'
 $('#agree').onclick=()=>{
  d.close()
  action('downloading',async()=>{await A.Install(engine?(cpu?'cpu':'gpu'):'sample');if(engine)await scan()})
 }
 d.showModal()
}
function reset(){
 $('#ctx').value='8192';$('#cache').value='f16';$('#experts').value='0';$('#threads').value='0';$('#backend').value='auto'
 switchType('native');setBusy('')
}
function sessions(){
 const target=$('#sessions');target.replaceChildren()
 if(!chats.length)write(target,'small','　对话仅在本次运行中保留')
 for(const c of chats){
  const b=write(target,'button','',c===current?'active':'')
  write(b,'span',c[0].content)
  b.onclick=()=>{if(!running){current=c;show('chat')}}
 }
}
function renderChat(){
 sessions()
 const stream=$('#stream');stream.replaceChildren()
 if(!current){
  const empty=write(stream,'div','','welcome')
  const img=write(empty,'img','');img.src='mark.svg';img.alt=''
  write(empty,'h1','你好，想聊点什么？')
  write(empty,'p',state.Ready?'对话在这台电脑上处理，退出后清空。':'先加载 GGUF 文件，或连接本机已有的模型服务。')
  const row=write(empty,'div','','bar')
  if(!state.Ready)write(row,'button','连接模型 →','primary').onclick=()=>show('models')
  else for(const s of ['写一封简短的邀请信','解释什么是量化','帮我制定学习计划'])write(row,'button',s,'plain').onclick=()=>{$('#prompt').value=s;$('#prompt').focus()}
 }else for(const line of current){
  const box=write(stream,'div','','msg '+line.role)
  if(line.role==='assistant'){
   const title=write(box,'strong','');const img=write(title,'img','');img.src='mark.svg';title.append('  Punpun')
  }
  write(box,'span',line.content||'正在生成…')
  if(line.stats)write(box,'small',line.stats)
 }
 stream.scrollTop=stream.scrollHeight
}
function stats(m){return `首字 ${m.FirstMS} ms · 总计 ${(m.DurationMS/1000).toFixed(2)} 秒`+(m.Tokens?` · ${m.Tokens} tokens`:'')}
async function send(){
 if(running==='chat'){await A.Cancel();return}
 if(!state.Ready){show('models');return toast('请先连接模型')}
 const prompt=$('#prompt').value.trim()
 if(!prompt||running)return
 if(!current){current=[];chats.unshift(current)}
 current.push({role:'user',content:prompt})
 const payload=current.slice(-23).map(({role,content})=>({role,content}))
 const reply={role:'assistant',content:''};current.push(reply)
 $('#prompt').value='';renderChat()
 await action('chat',async()=>{
   try{
    const m=await A.Chat(payload,Number($('#limit').value),Number($('#temp').value))
    reply.content=m.Text;reply.stats=stats(m)
   }catch(e){if(!reply.content)current.pop();throw e}
   finally{renderChat()}
 })
}
async function benchmark(){
 if(running==='bench'){await A.Cancel();return}
 if(!state.Ready){show('models');return toast('请先连接模型')}
 await action('bench',async()=>{
  records=[]
  const wrap=$('#results');wrap.replaceChildren()
  const table=write(wrap,'table',''),head=write(table,'tr','')
  for(const key of ['轮次','首字','耗时','输出长度','端到端速度'])write(head,'th',key)
  const question=[{role:'user',content:$('#testPrompt').textContent}]
  try{
   for(let n=0;n<4;n++){
    $('#phase').textContent=n?`测试中 · ${n}/3`:'正在预热'
    const m=await A.Chat(question,64,0)
    const row=write(table,'tr','')
    const speed=m.Tokens&&m.DurationMS?1000*m.Tokens/m.DurationMS:null
    for(const val of [n||'预热',m.FirstMS+' ms',m.DurationMS+' ms',m.Tokens||'未返回',speed?speed.toFixed(2)+' tok/s':'—'])write(row,'td',val)
    const {Text,...meta}=m
    records.push({...meta,warmup:n===0})
   }
   const times=records.slice(1).map(x=>x.DurationMS).sort((a,b)=>a-b)
   $('#phase').textContent='中位耗时 '+times[1]+' ms'
  }catch(ex){$('#phase').textContent='未完成';throw ex}
 })
}
async function init(){
 A=window.go.main.App
 switchType('native')
 await update()
 if(state.Initial){
  const c=state.Initial
  if([4096,8192,16384,32768,65536].includes(c.Context))$('#ctx').value=String(c.Context)
  $('#threads').value=c.Threads
  $('#experts').value=c.Experts
  if(['f16','q8_0','q4_0'].includes(c.Cache))$('#cache').value=c.Cache
  if(c.Backend==='cpu')$('#backend').value='cpu'
 }
 window.runtime.EventsOn('piece',part=>{
  if(running!=='chat'||!current)return
  const line=current.at(-1);line.content+=part
  const span=$('#stream .msg:last-child span')
  if(span){span.textContent=line.content;$('#stream').scrollTop=$('#stream').scrollHeight}
 })
 window.runtime.EventsOn('download',n=>$('#hint').textContent='已下载 '+(n/1048576).toFixed(1)+' MiB')
 for(const b of all('[data-page]'))b.onclick=()=>show(b.dataset.page)
 for(const b of all('[data-type]'))b.onclick=()=>{switchType(b.dataset.type);setBusy('')}
 for(const b of all('[data-pick]'))b.onclick=()=>action('pick',async()=>{await A.Choose(b.dataset.pick);if(b.dataset.pick==='engine')await scan()})
 $('#get-engine').onclick=()=>confirmDownload(true)
 $('#get-sample').onclick=()=>confirmDownload(false)
 $('#dismiss').onclick=()=>$('#confirm').close()
 $('#new').onclick=()=>{current=null;show('chat');$('#prompt').focus()}
 $('#profile').onclick=()=>{$('#ctx').value='8192';$('#cache').value='q8_0';$('#experts').value='26';$('#threads').value='16'}
 $('#reset').onclick=reset
 $('#provider').onchange=()=>switchType('other')
 $('#url').oninput=()=>$('#ids').replaceChildren()
 $('#scan').onclick=()=>action('scan',scan)
 $('#discover').onclick=()=>action('scan',async()=>{
  const list=await A.Models($('#url').value);$('#ids').replaceChildren()
  for(const name of list)$('#ids').add(new Option(name,name))
  toast(list.length?`找到 ${list.length} 个模型`:'没有可用的模型')
 })
 $('#start').onclick=()=>{
  if(running)return A.Cancel()
  if(state.Ready)return action('stop',()=>A.Stop())
  $('#hint').textContent='正在连接，本地大模型首次加载可能需要几分钟…'
  return action('connecting',async()=>{await A.Start(config());current=null;await update();show('chat')})
 }
 $('#composer').onsubmit=e=>{e.preventDefault();send()}
 $('#prompt').onkeydown=e=>{if(e.key==='Enter'&&!e.shiftKey&&!e.isComposing){e.preventDefault();send()}}
 $('#run').onclick=benchmark
 $('#copy').onclick=async()=>{if(!records.length)return toast('尚无结果');await window.runtime.ClipboardSetText(JSON.stringify(records,null,2));toast('已复制测试数据，未包含对话和文件路径')}
 sessions()
 await A.UIReady()
}
window.addEventListener('load',()=>init().catch(e=>toast(e.message||e)))
