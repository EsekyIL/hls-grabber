const test = require("node:test");
const assert = require("node:assert/strict");
const {normalizeSourceSearchResults} = require("./source-search.js");

test("source search rejects foreign URLs and deduplicates poster and title links",()=>{
  const result=normalizeSourceSearchResults([
    {title:"Poster",url:"/animeukr/12-show.html#watch"},
    {title:"Українська назва тайтлу",url:"https://uakino.best/animeukr/12-show.html?x=1"},
    {title:"Сторонній сайт",url:"https://example.com/12-show.html"},
    {title:"Небезпечна адреса",url:"javascript:alert(1)"},
    {title:"Навігація",url:"/animeukr/"},
  ],"https://uakino.best/index.php?do=search");
  assert.deepEqual(result,[{title:"Українська назва тайтлу",url:"https://uakino.best/animeukr/12-show.html"}]);
});
