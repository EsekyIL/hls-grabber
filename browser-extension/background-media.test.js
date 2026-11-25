const {test}=require('node:test'),assert=require('node:assert/strict'),vm=require('node:vm'),fs=require('node:fs'),path=require('node:path');
function setup(){
 const calls=[],title={textContent:'Show',getAttribute:()=>null};
 const voice={dataset:{translator_id:'42'},textContent:'Team',getAttribute:()=>null};
 const page={title:'Show',documentElement:{innerHTML:'initCDNSeriesEvents(123, 42); var dle_root = "/";'},querySelector:s=>s==='h1'?title:null,querySelectorAll:s=>s==='.b-translator__item'?[voice]:[]};
 const ep={dataset:{season_id:'2',episode_id:'8'},textContent:'Episode eight'};
 const context={URL,URLSearchParams,AbortSignal,setTimeout:fn=>{fn();},DOMParser:class{parseFromString(html){return html==='episodes'?{querySelectorAll:()=>[ep]}:page;}},fetch:async(url,init)=>{calls.push({url,init});return init?.method==='POST'?{ok:true,json:async()=>({success:true,episodes:'episodes',url:'[1080p]https://cdn.test/file.m3u8'})}:{ok:true,url,text:async()=>'<html>Show</html>'};},playerReferers:new Map()};
 vm.createContext(context);for(const file of ['cdn-api.js','background-media.js'])vm.runInContext(fs.readFileSync(path.join(__dirname,file),'utf8'),context);
 return {context,page,calls};
}
test('background catalog fetches only selected voice episodes with cookies and clears referer state',async()=>{
 const f=setup(),r=await f.context.backgroundRezkaCatalog('https://rezka.ag/1-show.html',['42']);
 assert.equal(r.voices[0].name,'Team');assert.equal(r.episodes[0].number,8);assert.equal(r.episodes[0].season,'2');
 assert.equal(f.calls.length,2);const post=f.calls[1];assert.equal(post.init.credentials,'include');assert.equal(new URLSearchParams(post.init.body).get('translator_id'),'42');assert.equal(f.context.playerReferers.size,0);
});
test('unknown voice and browser challenge fail without a rendering fallback',async()=>{
 const f=setup();await assert.rejects(()=>f.context.backgroundRezkaCatalog('https://rezka.ag/1-show.html',['99']),/недоступна/);
 f.page.title='Just a moment';await assert.rejects(()=>f.context.readBackgroundPage('https://rezka.ag/1-show.html'),/перевірку браузера/);
});
test('background episode resolution keeps the selected season and episode',async()=>{
 const f=setup(),answers=[];await f.context.backgroundRezkaResolve('https://rezka.ag/1-show.html',[{id:'job',translatorId:'42',season:'2',episode:'8'}],async r=>answers.push(r));
 assert.equal(answers[0].streams[0].quality,'1080p');const params=new URLSearchParams(f.calls[1].init.body);assert.equal(params.get('episode'),'8');assert.equal(params.get('season'),'2');
});
