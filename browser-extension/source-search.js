// Read search results from the site's normal search page in Firefox.
var extractSourceSearch = function(provider, pageDocument = document, pageURL = location.href) {
  const document = pageDocument;
  const title = document.title || "";
  if (/не бот|not a bot|just a moment|captcha|access denied|checking your browser/i.test(title) || document.querySelector("#anubis_challenge, #challenge-form, iframe[src*='captcha']")) {
    return {error:"Сайт просить перевірку браузера. Відкрий сайт у Firefox, пройди перевірку й повтори пошук."};
  }
  const scope = provider === "uakino" ? document.querySelector("#dle-content") : document.querySelector(".b-content__inline_items, .b-search__results, #dle-content");
  const cards = scope || document;
  const candidates = [...cards.querySelectorAll("a[href]")].map(link => {
    const card = link.closest(".b-content__inline_item, .movie-item, .movie-item-wrap");
    const heading = card?.querySelector(".b-content__inline_item-link a, .movie-title a, a.movie-title, .movie-title, .mov-t");
    const cardTitle = heading?.textContent?.replace(/\s+/g," ").trim();
    return {url:link.getAttribute("href") || link.href, title:cardTitle || (link.textContent || "").replace(/\s+/g," ").trim() || link.querySelector("img")?.alt || link.title || ""};
  });
  const items = normalizeSourceSearchResults(candidates, pageURL);
  if (items.length) return {items};
  const text = document.body?.innerText || document.body?.textContent || "";
  if (/ничего не найдено|нічого не знайдено|не знайдено жодного|по вашему запросу.*не найдено|за вашим запитом.*не знайдено|пошук не дав результатів/i.test(text)) return {items:[]};
  return {error:"Не вдалося розпізнати результати пошуку. Перевір сторінку у Firefox."};
};

var normalizeSourceSearchResults = function(candidates, pageURL) {
  const page = new URL(pageURL);
  const results = new Map();
  for (const candidate of candidates) {
    let url;
    try { url = new URL(candidate.url,page); } catch { continue; }
    const title = String(candidate.title || "").replace(/\s+/g," ").trim();
    if (url.protocol !== "https:" || url.hostname.replace(/^www\./,"") !== page.hostname.replace(/^www\./,"")) continue;
    if (!/\/\d+-[^/]+\.html$/.test(url.pathname) || title.length < 3 || /^(дивитися|смотреть|онлайн|детальніше|подробнее|hd|4k)$/i.test(title)) continue;
    url.hash = "";
    url.search = "";
    const previous = results.get(url.href);
    if (!previous || title.length > previous.title.length) results.set(url.href,{title,url:url.href});
    if (results.size >= 50) break;
  }
  return [...results.values()];
};

if (typeof module !== "undefined") module.exports = {normalizeSourceSearchResults};
