if(typeof importScripts === "function") importScripts("cdn-api.js","source-search.js","background-media.js");
// Міст між сторінкою і локальною панеллю: ловить плейлисти й віддає їх у
// /api/inbox, а сканеру повідомляє, що для поточного епізоду лінк уже є.

const sent = new Map();
const scanContexts = new Map();

// Плейлист не завжди має .m3u8 у шляху: частина плеєрів віддає його як
// /playlist?type=hls або /master?format=m3u8. Стара перевірка вимагала саме
// розширення й такі адреси не бачила зовсім.
const PLAYLIST_RE = /\.m3u8(?:[?#]|$)|[?&](?:type|format|ext)=m3u8|\/master(?:[?#]|$)/i;

// passive — «Ловити все на сторінках» у попапі. Вимкнено за замовчуванням:
// плейлисти з трафіку йдуть у панель лише під час сканування, запущеного
// кнопкою. Раніше перехоплення працювало завжди, і в панель потрапляло все,
// що грало в будь-якій вкладці.
async function settings() {
  return chrome.storage.local.get({passive: false, port: 8787});
}

// Старий прапорець «enabled» більше нічого не значить: прибираємо, щоб не
// плутав.
chrome.storage.local.remove("enabled").catch(() => {});

// Порти, де панель шукаємо, якщо вона не відповідає на збереженому.
//
// Досі порт був лише ручний: запустив панель з -port 8899 і забув вписати те
// саме число в попап — і Діагностика чесно казала «Не бачу», хоча обидві
// сторони працювали. Тепер розширення обходить звичні порти й запам'ятовує
// той, де відповіла саме панель (heartbeat з {"ok": true}, а не будь-яка
// програма на цьому порту).
const PANEL_PORTS = [8787, 8899, 8788, 8789, 8790, 8080, 8888, 9000];

async function pingPanel(port) {
  try {
    const response = await fetch(`http://127.0.0.1:${port}/api/bridge/heartbeat`, {
      method: "POST",
      headers: {"Content-Type": "application/json"},
      body: JSON.stringify({version: chrome.runtime.getManifest().version, browser: "Firefox"}),
      signal: AbortSignal.timeout(2000)
    });
    if (!response.ok) return false;
    const data = await response.json().catch(() => null);
    return data?.ok === true;
  } catch (_) {
    return false;
  }
}

// Один пошук за раз: heartbeat приходить і від будильника, і від кожної
// вкладки, і без цього вимкнена панель давала б десятки паралельних обходів.
let discovering = null;

async function heartbeat() {
  const {port} = await settings();
  if (await pingPanel(port)) return;
  if (discovering) return discovering;
  discovering = (async () => {
    for (const candidate of PANEL_PORTS) {
      if (candidate === port) continue;
      if (await pingPanel(candidate)) {
        await chrome.storage.local.set({port: candidate});
        return;
      }
    }
  })().finally(() => { discovering = null; });
  return discovering;
}

async function sendURL(url, tabId, context) {
  // Сканеру кажемо ПЕРШИМ ділом — до settings(), до всього. Його темп не має
  // залежати ні від сховища, ні від локального сервера.
  //
  // seq відсіює лінки, що приїхали під попередній епізод: такий сигнал не
  // має рухати сканер далі, інакше поточний епізод лишиться без адреси.
  if (tabId >= 0 && context.seq) {
    chrome.tabs.sendMessage(tabId, {type: "link-captured", seq: context.seq, url}).catch(() => {});
  }

  const {passive, port} = await settings();

  // Контекст сюди приходить готовим, знятим синхронно в момент СТАРТУ
  // запиту. Спершу він читався тут, перед самим fetch, тобто вже після
  // кількох await'ів — і сканер устигав перейти на наступний епізод. Лінк
  // їхав із чужою міткою, на сервері збігався з парою «озвучка + сезон +
  // епізод» уже наявного запису й мовчки викидався як дублікат. Один
  // повільний епізод коштував одного лінка: 61 → 59.
  //
  // Порожній контекст — ознака того, що фонову сторінку встигли вивантажити
  // разом із Map. Дістаємо з session-сховища, воно це переживає.
  if (tabId >= 0 && !context.seq) {
    try {
      const saved = await chrome.storage.session.get("ctx:" + tabId);
      context = saved["ctx:" + tabId] || context;
    } catch (_) {}
  }

  // Без сканування на цій вкладці — лише якщо людина сама ввімкнула «Ловити
  // все на сторінках».
  if (!context.seq && !passive) return;

  const now = Date.now();
  if (now - (sent.get(url) || 0) < 30_000) return;
  sent.set(url, now);

  try {
    await heartbeat();
    let tab = {}, metadata = context;
    if (tabId >= 0) {
      try { tab = await chrome.tabs.get(tabId); } catch (_) {}
      if (!metadata.title) try { metadata = await chrome.tabs.sendMessage(tabId, {type: "page-metadata"}); } catch (_) {}
    }
    await fetch(`http://127.0.0.1:${port}/api/inbox`, {
      method: "POST",
      headers: {"Content-Type": "application/json"},
      body: JSON.stringify({url, title: metadata.title || tab.title || "", pageUrl: metadata.pageUrl || tab.url || "", voice: metadata.voice || "", season: metadata.season || "", episode: metadata.episode || ""})
    });
    await chrome.action.setBadgeBackgroundColor({color: "#9bd51f"});
    await chrome.action.setBadgeText({text: "HLS"});
    setTimeout(() => chrome.action.setBadgeText({text: ""}), 1800);
  } catch (_) {
    await chrome.action.setBadgeBackgroundColor({color: "#e05762"});
    await chrome.action.setBadgeText({text: "!"});
  }
}

// Знахідка з API сайту.
//
// Іде окремим шляхом від перехоплення трафіку: там ми маємо одну адресу й
// мусимо здогадуватись про якість, а тут приходить готовий набір усіх
// якостей одразу. Дедуплікація за 30 секунд тут теж ні до чого — обхід і так
// питає кожен епізод рівно раз.
async function sendStreams(payload) {
  const {port} = await settings();
  try {
    await fetch(`http://127.0.0.1:${port}/api/inbox`, {
      method: "POST",
      headers: {"Content-Type": "application/json"},
      body: JSON.stringify(payload)
    });
    await chrome.action.setBadgeBackgroundColor({color: "#0cfc6c"});
    await chrome.action.setBadgeText({text: "OK"});
    setTimeout(() => chrome.action.setBadgeText({text: ""}), 1200);
  } catch (_) {
    await chrome.action.setBadgeBackgroundColor({color: "#ec2b2e"});
    await chrome.action.setBadgeText({text: "!"});
  }
}

// ── Стан сканування для попапа ──────────────────────────────────────────
//
// Попап Firefox знищується, щойно втрачає фокус, а прохід триває хвилини.
// Через це підсумок, який повертав start-scan, не бачив ніхто: обіцянка
// «покажу результат» жила рівно доти, доки вікно відкрите.
//
// Тому стан тримає фон. Копія в storage.session — на випадок, коли Firefox
// вивантажить фонову сторінку між подіями: без неї попап після пробудження
// показував би порожню форму посеред активного сканування.
let scanState = {running: false, completed: 0, tabId: null, result: null, startedAt: 0};

function saveScanState() {
  chrome.storage.session.set({scanState}).catch(() => {});
}

async function loadScanState() {
  try {
    const saved = await chrome.storage.session.get("scanState");
    if (saved.scanState) scanState = saved.scanState;
  } catch (_) {}
}

// ── Виконання команд панелі ─────────────────────────────────────────────
//
// Панель кладе завдання в чергу, ми забираємо його на кожному heartbeat.
// Опитування, а не сокет: фонову сторінку в Firefox вивантажують між
// подіями, і постійне з'єднання довелося б відновлювати після кожного
// пробудження.

let commandBusy = false;

async function report(port, payload) {
  try {
    await fetch(`http://127.0.0.1:${port}/api/bridge/result`, {
      method: "POST",
      headers: {"Content-Type": "application/json"},
      body: JSON.stringify(payload)
    });
  } catch (_) {}
}

// Чи має розширення доступ до сайтів.
//
// У Firefox MV3 host_permissions НЕ видаються при встановленні — їх дає
// людина вручну. Без дозволу content script не впроваджується взагалі, і
// сторінка виглядає німою: завантажилась, адреса правильна, а на
// повідомлення не відповідає.
//
// Клік по кнопці розширення дає тимчасовий доступ до АКТИВНОЇ вкладки
// (activeTab) — тому ручне сканування з попапа працює навіть без дозволу, а
// фонова вкладка з панелі мовчить. Найпідступніше саме це: половина
// сценаріїв працює, і причина здається якою завгодно, тільки не дозволами.
async function hasSiteAccess() {
  try {
    return await chrome.permissions.contains({origins: ["<all_urls>"]});
  } catch (_) {
    // Немає самого API — вважаємо, що доступ є: краще спробувати й
    // отримати справжню помилку, ніж відмовити через власну недовіру.
    return true;
  }
}

// Чекає, поки у вкладці з'явиться наш content script.
//
// tabs.create повертається одразу, а скрипт вставляється аж на
// document_idle: без цього очікування перше ж повідомлення полетіло б у
// порожнечу, і команда мовчки нічого не зробила б.
//
// На половині шляху пробуємо впровадити скрипт САМІ. Оголошення в маніфесті
// не спрацьовує там, де сторінка так і не стала звичайною: перенаправлення,
// сторінка помилки мережі, перевірка «ти не робот». Явне впровадження або
// пробиває це, або чесно каже, що не змогло.
async function waitForContentScript(tabId, timeoutMs = 40000) {
  const deadline = Date.now() + timeoutMs;
  let injected = false;
  let lastError = "";
  let injectError = "";

  while (Date.now() < deadline) {
    try {
      const catalog = await chrome.tabs.sendMessage(tabId, {type: "get-catalog"});
      if (catalog) return catalog;
      lastError = "порожня відповідь від сторінки";
    } catch (error) {
      lastError = error?.message || String(error);
    }

    // Пробуємо впровадити ОДРАЗУ, а не на половині шляху: якщо оголошення в
    // маніфесті не спрацювало, чекати ще двадцять секунд нема сенсу — воно
    // не спрацює й далі.
    if (!injected) {
      injected = true;
      try {
        await chrome.scripting.executeScript({
          target: {tabId},
          files: ["cdn-api.js", "uakino.js", "content-script.js"],
        });
        injectError = "";
      } catch (error) {
        // Зберігаємо ОКРЕМО від lastError: та перезаписується на кожній
        // ітерації повідомленням «receiving end does not exist», і справжня
        // причина — відмова у впровадженні — губилась під нею. Саме вона
        // тут і цінна: у ній Firefox пише, чого бракує.
        injectError = error?.message || String(error);
      }
    }
    await new Promise(resolve => setTimeout(resolve, 500));
  }

  // Помилка має називати причину, а не лише факт. Досі тут було голе
  // «сторінка не відповіла вчасно», і воно однаково звучало і для збою
  // мережі, і для перевірки «ти не робот», і для чужої вкладки.
  let where = "";
  try {
    const tab = await chrome.tabs.get(tabId);
    where = ` Вкладка: ${tab.status || "?"}, ${tab.url || "адреса невідома"}.`;
  } catch (_) {}
  const why = injectError ? ` Впровадження скрипта: ${injectError}.` : "";
  throw new Error(
    `сторінка не відповіла за ${Math.round(timeoutMs / 1000)} с.${where}${why} ${lastError}`.trim(),
  );
}

async function runCommand(command, port) {
  if (command.kind === "source-search") return runSourceSearch(command,port);
  if (command.kind === "media-catalog") return runMediaCatalog(command,port);
  if (command.kind === "stream-capture") return runStreamCapture(command,port);
  // Перевіряємо ДО відкриття вкладки: інакше людина дивиться сорок секунд
  // на порожнє очікування, щоб отримати «сторінка не відповіла» — при тому
  // що сторінка ні до чого.
  if (!(await hasSiteAccess())) {
    await report(port, {
      id: command.id, state: "failed",
      error: "Розширенню не надано доступ до сайтів. Firefox → Додатки → " +
        "HLS Grabber Bridge → Дозволи → «Доступ до даних для всіх сайтів». " +
        "Або натисни «Дозволити доступ» у попапі розширення.",
    });
    return;
  }

  // Спершу шукаємо вже відкриту вкладку з цією адресою.
  //
  // Не заради економії: у вкладці, яку відкрила людина, content script
  // працює напевно — саме там проходить ручне сканування з попапа. Вкладка ж,
  // створена самим розширенням, у Firefox інколи лишається без скрипта, і
  // ззовні це виглядає як німа сторінка.
  //
  // Чужу вкладку в кінці НЕ закриваємо: людина її відкрила, їй і вирішувати.
  let tab = null;
  let borrowed = false;
  try {
    const [found] = await chrome.tabs.query({url: command.url.split("#")[0]});
    if (found) { tab = found; borrowed = true; }
  } catch (_) {}
  if (!tab) {
    // Вкладка фонова: сенс усього задуму в тому, щоб не сидіти й не
    // дивитись. Працює це завдяки stay-awake.js для клікалки; обхід через
    // API сайту видимості не потребує взагалі.
    tab = await chrome.tabs.create({url: command.url, active: false});
  }
  try {
    const catalog = await waitForContentScript(tab.id);
    if (!catalog.supported) throw new Error(catalog.error || "на цій сторінці адаптер не знайшов серіал");

    if (command.kind === "probe") {
      await report(port, {
        id: command.id, state: "ready",
        title: catalog.title, translators: catalog.translators
      });
      return;
    }

    await report(port, {id: command.id, state: "running", title: catalog.title, translators: catalog.translators});
    const result = await chrome.tabs.sendMessage(tab.id, {type: "start-scan", translatorIds: command.voices});
    if (result?.error) throw new Error(result.error);
    await report(port, {
      id: command.id, state: "done", title: catalog.title, translators: catalog.translators,
      completed: result?.completed || 0, missed: (result?.missed || []).length, retries: result?.retries || 0
    });
  } catch (error) {
    await report(port, {id: command.id, state: "failed", error: error.message});
  } finally {
    // Закриваємо лише те, що відкрили самі: інакше після десятка серіалів у
    // Firefox висіла б купа сторінок, про які ніхто не просив, — а чужу
    // вкладку зачинити було б просто грубо.
    if (!borrowed) {
      try { await chrome.tabs.remove(tab.id); } catch (_) {}
    }
  }
}

// ── Захоплення потоку з будь-якої сторінки плеєра ─────────────────────────
//
// ReelFlow просить звук серії, яку віддає лише вбудований плеєр (Moon на AnimeON):
// адресу потоку плеєр бере сам під час звичайного відтворення. Відкриваємо сторінку
// у фоновій вкладці БЕЗ ЗВУКУ, беремо перший HLS-плейлист, який вона запитає, і
// одразу закриваємо вкладку.
const captureTabs = new Map();
const CAPTURE_TIMEOUT = 45_000;
async function runStreamCapture(command, port) {
  let tab;
  const send = async result => {
    const response = await fetch(`http://127.0.0.1:${port}/api/source-search/result`, {method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify({id: command.id, ...result}), signal: AbortSignal.timeout(10000)});
    if (!response.ok) throw new Error("Грабер не прийняв адресу потоку.");
  };
  try {
    if (!(await hasSiteAccess())) throw new Error("Надай Firefox-мосту доступ до сайтів.");
    await send({state: "running"});
    let resolveFound;
    const found = new Promise(resolve => { resolveFound = resolve; });
    // Спершу порожня вкладка без звуку й слухач, потім сторінка — щоб не пропустити ранній запит.
    tab = await chrome.tabs.create({url: "about:blank", active: false});
    captureTabs.set(tab.id, (url, referer) => resolveFound({url, referer}));
    try { await chrome.tabs.update(tab.id, {muted: true}); } catch (_) {}
    await chrome.tabs.update(tab.id, {url: command.url});
    const timer = new Promise(resolve => setTimeout(() => resolve(null), CAPTURE_TIMEOUT));
    const hit = await Promise.race([found, timer]);
    if (!hit) throw new Error(`Плеєр не віддав потік за ${CAPTURE_TIMEOUT / 1000} с.`);
    await send({state: "done", items: [{title: hit.referer || command.url, url: hit.url}]});
  } catch (error) {
    try { await send({state: "failed", error: error.message}); } catch (_) {}
  } finally {
    if (tab) { captureTabs.delete(tab.id); try { await chrome.tabs.remove(tab.id); } catch (_) {} }
  }
}

// ── Сторінки зовнішніх плеєрів ──────────────────────────────────────────
//
// uakino показує відео через ashdi: адреса .m3u8 лежить у сторінці плеєра на
// чужому домені. Зі сторінки сайту її не прочитати — CORS, — а фон
// розширення з доступом до сайтів може.
//
// Плеєр перевіряє, звідки його вбудували, і без Referer сайту віддає
// заглушку. fetch не дозволяє підставити чужий Referer, тож додаємо його
// перехопленням запиту — лише нашим, фоновим (tabId -1), і лише для адрес,
// які зараз запитуємо.
const playerReferers = new Map();

try {
  chrome.webRequest.onBeforeSendHeaders.addListener(
    details => {
      const referer = playerReferers.get(details.url);
      if (details.tabId !== -1 || !referer) return {};
      const headers = details.requestHeaders.filter(header => header.name.toLowerCase() !== "referer");
      headers.push({name: "Referer", value: referer});
      return {requestHeaders: headers};
    },
    {urls: ["<all_urls>"]},
    ["blocking", "requestHeaders"]
  );
} catch (_) {
  // Без webRequestBlocking (Chromium MV3) запит піде без Referer. Плеєр, що
  // його не вимагає, однаково відповість; той, що вимагає, дасть зрозумілу
  // помилку «не знайшлося адреси відео».
}

async function fetchPlayerPage(url, referer) {
  try {
    if (!/^https?:\/\//.test(url)) throw new Error("незрозуміла адреса плеєра");
    playerReferers.set(url, referer || "");
    const response = await fetch(url, {credentials: "omit", cache: "no-store"});
    if (!response.ok) throw new Error(`плеєр відповів ${response.status}`);
    return {html: await response.text()};
  } catch (error) {
    return {error: error?.message || String(error)};
  } finally {
    playerReferers.delete(url);
  }
}

// ── Свіжі посилання для черги ───────────────────────────────────────────
//
// Підписані адреси сайту протухають, поки серія чекає в черзі. Панель тоді
// просить свіжу, і взяти її можна лише зі сторінки серіалу — з її куками.
//
// Окремий канал і окремий прапорець зайнятості: обхід серіалу триває
// хвилинами, і якби оновлення стояли за ним у тій самій черзі, панель
// давно перестала б чекати.

let resolveBusy = false;

async function reportResolved(port, payload) {
  try {
    await fetch(`http://127.0.0.1:${port}/api/bridge/resolved`, {
      method: "POST",
      headers: {"Content-Type": "application/json"},
      body: JSON.stringify(payload)
    });
  } catch (_) {}
}

// Обробляє запити однієї сторінки в одній вкладці: коли протухла вся
// черга, відкривати сайт заново на кожну серію було б і довго, і грубо.
async function resolveForPage(url, commands, port) {
  const fail = async error => {
    for (const command of commands) await reportResolved(port, {id: command.id, error});
  };
  if (!(await hasSiteAccess())) {
    await fail("розширенню не надано доступ до сайтів");
    return;
  }

  if(typeof isRezkaURL==='function' && isRezkaURL(url)) {
    try{await backgroundRezkaResolve(url,commands,payload=>reportResolved(port,payload));}catch(error){await fail(error.message);}
    return;
  }
  let tab = null;
  let borrowed = false;
  try {
    const [found] = await chrome.tabs.query({url: url.split("#")[0]});
    if (found) { tab = found; borrowed = true; }
  } catch (_) {}
  try {
    if (!tab) tab = await chrome.tabs.create({url, active: false});
    await waitForContentScript(tab.id);
    for (const command of commands) {
      let answer;
      try {
        answer = await chrome.tabs.sendMessage(tab.id, {type: "resolve-episode", ...command});
      } catch (error) {
        answer = {error: error?.message || String(error)};
      }
      await reportResolved(port, {id: command.id, streams: answer?.streams || [], error: answer?.error || ""});
    }
  } catch (error) {
    await fail(error?.message || String(error));
  } finally {
    if (tab && !borrowed) {
      try { await chrome.tabs.remove(tab.id); } catch (_) {}
    }
  }
}

async function pollResolves() {
  if (resolveBusy) return;
  const {port} = await settings();

  let commands = [];
  try {
    const response = await fetch(`http://127.0.0.1:${port}/api/bridge/resolves`);
    if (!response.ok) return;
    commands = await response.json();
  } catch (_) { return; }
  if (!commands.length) return;

  resolveBusy = true;
  try {
    const byPage = new Map();
    for (const command of commands) {
      if (!byPage.has(command.url)) byPage.set(command.url, []);
      byPage.get(command.url).push(command);
    }
    for (const [url, group] of byPage) await resolveForPage(url, group, port);
  } finally {
    resolveBusy = false;
  }
}

async function pollCommands() {
  if (commandBusy) return;
  const {port} = await settings();

  let commands = [];
  try {
    const response = await fetch(`http://127.0.0.1:${port}/api/bridge/commands`);
    if (!response.ok) return;
    commands = await response.json();
  } catch (_) { return; }
  if (!commands.length) return;

  commandBusy = true;
  try {
    // По одній за раз: обхід ходить по чужому сайту, і два паралельні
    // прогони — найшвидший спосіб отримати блокування.
    for (const command of commands) await runCommand(command, port);
  } finally {
    commandBusy = false;
  }
}

// Сповіщення про кінець сканування.
//
// Прохід триває хвилини, а попап зникає, щойно втрачає фокус. Без сповіщення
// лишалось або сидіти й дивитись на лічильник, або щоразу відкривати попап і
// перевіряти. Зупинку людиною не сповіщаємо: про неї людина й так знає.
function scanSummaryText(result) {
  if (!result) return "Сканування завершено.";
  if (result.error) return `Помилка: ${result.error}`;
  const missed = result.missed || [];
  let text = `Знайдено посилань: ${result.completed || 0}.`;
  if (missed.length) text += ` Без посилання: ${missed.length}.`;
  if (result.blind) text += " Працював за таймером, перевір панель.";
  return text;
}

function notifyScanFinished(result, tab) {
  if (result?.cancelled || !chrome.notifications) return;
  const title = (tab?.title || "").replace(/\s+/g, " ").trim();
  chrome.notifications.create("scan-finished:" + (tab?.id ?? -1), {
    type: "basic",
    title: result?.error ? "Сканування не вдалось" : "Сканування завершено",
    message: title ? `${title}\n${scanSummaryText(result)}` : scanSummaryText(result)
  }).catch(() => {});
}

// Клік по сповіщенню веде на ту вкладку, яку сканували.
chrome.notifications?.onClicked.addListener(async id => {
  chrome.notifications.clear(id).catch(() => {});
  const tabId = Number(id.split(":")[1]);
  if (!(tabId >= 0)) return;
  try {
    const tab = await chrome.tabs.update(tabId, {active: true});
    await chrome.windows.update(tab.windowId, {focused: true});
  } catch (_) {}
});

chrome.runtime.onMessage.addListener((message, sender, sendResponse) => {
  if (message?.type === "bridge-heartbeat") heartbeat();
  if (message?.type === "scan-context" && sender.tab?.id >= 0) {
    // Дублюємо в session-сховище. Firefox тримає фонову сторінку як event
    // page і вивантажує її між подіями — разом із цією Map. Без копії
    // сканер після такого вивантаження чекав би на сигнал, якого вже нема
    // кому надіслати, тобто по вісім секунд на кожен епізод.
    const key = "ctx:" + sender.tab.id;
    if (message.context) {
      scanContexts.set(sender.tab.id, message.context);
      chrome.storage.session.set({[key]: message.context}).catch(() => {});
    } else {
      scanContexts.delete(sender.tab.id);
      chrome.storage.session.remove(key).catch(() => {});
    }
  }
  if (message?.type === "cdn-found") sendStreams(message.payload);
  if (message?.type === "player-page") {
    fetchPlayerPage(message.url, message.referer).then(sendResponse);
    return true;
  }
  if (message?.type === "scan-progress") {
    scanState = {
      ...scanState,
      running: true,
      completed: message.completed,
      tabId: sender.tab?.id ?? scanState.tabId,
      result: null,
      startedAt: scanState.startedAt || Date.now(),
    };
    saveScanState();
    chrome.action.setBadgeBackgroundColor({color: "#0cebfc"});
    chrome.action.setBadgeText({text: String(message.completed)});
  }
  if (message?.type === "scan-finished") {
    scanState = {...scanState, running: false, result: message.result || null};
    saveScanState();
    chrome.action.setBadgeText({text: ""});
    notifyScanFinished(message.result, sender.tab);
  }
  if (message?.type === "get-scan-state") {
    // Асинхронна відповідь: стан міг лишитись лише в storage.session, якщо
    // фонову сторінку встигли вивантажити.
    loadScanState().then(() => sendResponse(scanState));
    return true;
  }
});

// onBeforeRequest, а не onCompleted.
//
// URL відома вже на старті запиту, тож чекати на завершення не було потреби
// — а саме з цього очікування й росли втрати. Клік по наступному епізоду
// обривав запит попереднього, і onCompleted для нього НЕ спрацьовував
// узагалі: такий лінк не губився в дедуплікації, він просто ніколи не
// надсилався. Плюс подія на старті приходить раніше за завершення, тож і
// сканер раніше йде далі.
//
// Платимо тим, що ловимо й ті плейлисти, які потім віддадуть 404. Мати
// адресу, яку можна перевірити, краще, ніж мовчки не мати нічого.
chrome.webRequest.onBeforeRequest.addListener(
  details => {
    if (!PLAYLIST_RE.test(details.url)) return;
    // Вкладка, відкрита для захоплення потоку (runStreamCapture): перший плейлист
    // і є відповідь. Адреса фрейму плеєра — для Referer при завантаженні.
    const capture = details.tabId >= 0 ? captureTabs.get(details.tabId) : null;
    if (capture) { capture(details.url, details.documentUrl || details.originUrl || ""); return; }
    // Власні запити розширення не ловимо. Фон сам читає master-плейлист
    // ashdi, щоб дізнатись якості, і без цієї перевірки кожна така адреса
    // ще раз приходила в панель — без озвучки й сезону, дублем серії.
    if (playerReferers.has(details.url) || /^moz-extension:/.test(details.originUrl || "")) return;
    // Контекст знімаємо ТУТ, синхронно: це справжній момент старту запиту,
    // і жодного проміжку, за який сканер устиг би переїхати, тут немає.
    const context = details.tabId >= 0 ? (scanContexts.get(details.tabId) || {}) : {};
    sendURL(details.url, details.tabId, context);
  },
  {urls: ["<all_urls>"]}
);

// Вкладку закрили — контекст більше ні до чого. Без цього Map ріс би на
// кожне сканування аж до перезапуску браузера.
chrome.tabs.onRemoved.addListener(tabId => {
  scanContexts.delete(tabId);
  chrome.storage.session.remove("ctx:" + tabId).catch(() => {});
});

// Будильник — єдине, що тримає міст живим, коли жодної сторінки сайту не
// відкрито. Він і серцебиття шле, і чергу команд опитує.
//
// Цей блок був помилково вставлений УСЕРЕДИНУ sendURL: заміна пішла на
// перший рядок «heartbeat();» у файлі, а ним виявився await усередині
// відправки посилання. Синтаксично все лишалось правильним, тож ані
// збірка, ані перевірка синтаксису нічого не помітили — а насправді
// будильник створювався лише після перехоплення плейлиста. Без відкритої
// сторінки панель через 75 секунд бачила «Firefox не підключений», а
// команда навічно лишалась у черзі.
//
// Alarms, а не setInterval: таймери фонової сторінки вмирають разом із її
// вивантаженням, а будильник її ж і будить.
chrome.alarms.create("bridge-poll", {periodInMinutes: 0.25});
chrome.alarms.onAlarm.addListener(alarm => {
  if (alarm.name !== "bridge-poll") return;
  heartbeat();
  pollCommands();
  pollResolves();
});

heartbeat();
pollCommands();
pollResolves();

async function waitForSearchPage(tabId, expectedURL, timeoutMs=40000) {
  const deadline=Date.now()+timeoutMs;
  const expected=new URL(expectedURL);
  while(Date.now()<deadline) {
    const current=await chrome.tabs.get(tabId);
    let url;
    try{url=new URL(current.url);}catch{}
    // A newly created Firefox tab can report complete while still at about:blank.
    // Script injection there reports misleading missing host permission errors.
    if(current.status==="complete" && url?.protocol==="https:" && url.hostname===expected.hostname) return;
    if(current.status==="complete" && current.url?.startsWith("about:neterror")) throw new Error("Firefox не зміг відкрити сторінку пошуку. Перевір доступ до сайту.");
    await new Promise(resolve=>setTimeout(resolve,250));
  }
  throw new Error("Сторінка пошуку довго відповідає. Перевір доступ до сайту у Firefox.");
}

async function runSourceSearch(command, port) {
  const send=async result=>{const response=await fetch(`http://127.0.0.1:${port}/api/source-search/result`,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({id:command.id,...result}),signal:AbortSignal.timeout(10000)});if(!response.ok)throw new Error('Грабер не прийняв пошук.');};
  try{
    if(!(await hasSiteAccess()))throw new Error('Надай Firefox-мосту доступ до сайтів.');
    await send({state:'running'});const page=await readBackgroundPage(command.url);
    const answer=extractSourceSearch(command.provider,page.document,command.url);if(answer.error)throw new Error(answer.error);
    await send({state:'done',items:answer.items});
  }catch(error){try{await send({state:'failed',error:error.message});}catch(_){}}
}

async function runMediaCatalog(command,port) {
  let tab;
  const send=async result=>{
    const response=await fetch(`http://127.0.0.1:${port}/api/source-search/result`,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({id:command.id,...result}),signal:AbortSignal.timeout(10000)});
    if(!response.ok) throw new Error("Грабер не прийняв каталог серій.");
  };
  try {
    if(!(await hasSiteAccess())) throw new Error("Надай Firefox-мосту доступ до сайтів.");
    await send({state:"running"});
    if(isRezkaURL(command.url)){await send({state:'done',catalog:await backgroundRezkaCatalog(command.url,command.voices||[])});return;}
    tab=await chrome.tabs.create({url:command.url,active:false});
    await waitForContentScript(tab.id);
    const catalog=await chrome.tabs.sendMessage(tab.id,{type:"reelflow-catalog",voices:command.voices || []});
    if(!catalog || catalog.error) throw new Error(catalog?.error || "Онови Firefox-міст і повтори отримання каталогу.");
    await send({state:"done",catalog});
  } catch(error) {
    try{await send({state:"failed",error:error.message});}catch(_){}
  } finally {
    if(tab) try{await chrome.tabs.remove(tab.id);}catch(_){}
  }
}
