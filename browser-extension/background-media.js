// Inert HTML plus the site's JSON API: no rendered page, player or focus change.
function isRezkaURL(url) {try{return /(^|\.)(?:hd)?rezka\./i.test(new URL(url).hostname);}catch{return false;}}
async function readBackgroundPage(url) {
  if(typeof DOMParser==='undefined')throw new Error('Фонове читання потребує Firefox. Вкладку автоматично не відкриватимемо.');
  const expected=new URL(url);if(expected.protocol!=='https:')throw new Error('Потрібна HTTPS-сторінка.');
  const response=await fetch(url,{credentials:'include',signal:AbortSignal.timeout(20000)});
  if(!response.ok)throw new Error(`Сайт відповів ${response.status}. Перевір доступ вручну у Firefox.`);
  if(response.url&&new URL(response.url).origin!==expected.origin)throw new Error('Сайт перенаправив запит. Перевір доступ вручну у Firefox.');
  const html=await response.text();if(html.length>4*1024*1024)throw new Error('Сторінка завелика для фонового читання.');
  const document=new DOMParser().parseFromString(html,'text/html');
  if(/not a bot|just a moment|captcha|access denied|checking your browser|не бот/i.test(document.title||'')||document.querySelector('#anubis_challenge, #challenge-form, iframe[src*="captcha"]'))throw new Error('Сайт просить перевірку браузера. Пройди її вручну у Firefox; автоматично вкладку не відкриватимемо.');
  return {url,document};
}
function backgroundRezkaVoices(page) {
  const doc=page.document,text=n=>(n?.getAttribute('title')||n?.textContent||'').replace(/\s+/g,' ').trim();
  const voices=[...doc.querySelectorAll('.b-translator__item')].map(n=>({id:n.dataset.translator_id||'',name:text(n)})).filter(v=>v.id);
  if(!voices.length){const params=cdnPageParams(doc);if(params.translatorId){let name='';for(const row of doc.querySelectorAll('.b-post__info tr')){const cells=row.querySelectorAll('td');if(cells.length>=2&&/в\s+перев|в\s+перекл/i.test(text(cells[0]))){name=text(cells[1]);break;}}voices.push({id:params.translatorId,name:name||'Озвучка'});}}
  return voices;
}
async function backgroundRezkaCatalog(url, selected) {
  const page=await readBackgroundPage(url),params=cdnPageParams(page.document),voices=backgroundRezkaVoices(page);
  if(!params.itemId||!voices.length)throw new Error('Сторінка не віддала каталог Rezka. Перевір доступ вручну у Firefox.');
  const result={title:page.document.querySelector('h1')?.textContent?.trim()||page.document.title,voices,episodes:[],notice:''};
  for(const id of [...new Set(selected)]){
    const voice=voices.find(v=>v.id===id);if(!voice)throw new Error('Вибрана озвучка більше недоступна. Онови каталог.');
    const episodes=params.kind==='movie'?[{season:'1',episode:'1',title:'Фільм'}]:cdnParseEpisodes((await cdnApi({id:params.itemId,translator_id:id,favs:params.favs,action:'get_episodes'},page)).episodes);
    for(const ep of episodes){if(!/^\d+$/.test(ep.episode))continue;result.episodes.push({page_url:url,translator_id:id,voice:voice.name,season:String(ep.season),number:Number(ep.episode),title:ep.title||''});}
    await new Promise(resolve=>setTimeout(resolve,500));
  }
  return result;
}
async function backgroundRezkaResolve(url, commands, report) {
  const page=await readBackgroundPage(url),params=cdnPageParams(page.document),voices=backgroundRezkaVoices(page);
  if(!params.itemId)throw new Error('Не вдалося прочитати параметри Rezka без вкладки.');
  for(const command of commands){
    try{const id=command.translatorId||voices.find(v=>v.name===command.voice)?.id||params.translatorId;
    const data=await cdnApi({id:params.itemId,translator_id:id,season:command.season,episode:command.episode,favs:params.favs,action:params.kind==='movie'?'get_movie':'get_stream',is_camrip:params.camrip,is_ads:params.ads,is_director:params.director},page);
    const streams=cdnParseStreams(data.url);if(!streams.length)throw new Error('Сайт не віддав адресу серії.');await report({id:command.id,streams});
    }catch(error){await report({id:command.id,error:error.message});}
  }
}
