-- Replace the photos and the track of a trip report. New names must be pending uploads.
-- Photos no longer listed lose their files.
local p, now, user, id, version, photos, track = ARGV[1], tonumber(ARGV[2]), ARGV[3], ARGV[4], ARGV[5], ARGV[6], ARGV[7] or ''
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
local oldTrack = field('track') or ''
local newTrack = track ~= '' and track ~= oldTrack
-- A suspended member can still take a photo or a track down.
if (#added > 0 or newTrack) and barred(p,user,field('sub'),now) then return restriction end
if not photosReady(p,added,now) then return '!Your photos expired. Add them again.' end
if newTrack and not photosReady(p,trackNames(track),now) then return '!Your track expired. Add it again.' end
if track ~= oldTrack then
    for _,name in ipairs(trackNames(oldTrack)) do call('ZADD',p..'photos:drop',0,name) end
    if newTrack then linkTrack(p,item,track) else call('HDEL',item,'track') end
end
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
