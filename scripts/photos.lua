-- Replace the photos of a trip report. New names must be pending uploads.
-- Photos no longer listed lose their files.
local p, now, user, id, version, photos = ARGV[1], tonumber(ARGV[2]), ARGV[3], ARGV[4], ARGV[5], ARGV[6]
local call, item = redis.call, p..'i:'..ARGV[4]
local function field(name) return call('HGET',item,name) end
if field('author') ~= user or not call('HGET',p..'u:'..user,'created') or field('root') ~= id
    or field('status') ~= 'live' or not field('trip') then
    return '!Item unavailable.'
end
if now >= tonumber(field('time')) + discussionWindow(item) then return '!You can change photos for a year.' end
if (field('version') or '0') ~= version then return '!This item changed. Reload before continuing.' end
local current, kept, added = photoNames(field('photos')), {}, {}
for _,name in ipairs(current) do kept[name] = false end
for _,name in ipairs(photoNames(photos)) do
    if kept[name] == nil then added[#added+1] = name else kept[name] = true end
end
-- A suspended member can still take a photo down.
if #added > 0 and barred(p,user,field('sub'),now) then return restriction end
if not photosReady(p,added,now) then return '!Your photos expired. Add them again.' end
for _,name in ipairs(current) do
    if not kept[name] then call('ZADD',p..'photos:drop',0,name) end
end
linkPhotos(p,item,added,photos)
if photos == '' then call('HDEL',item,'photos') end
call('HINCRBY',item,'version',1)
call('HDEL',item,'review')
call('DEL',p..'reported-version:'..id)
invalidateItem(p,field('sub'),id,true)
return 'edited'
