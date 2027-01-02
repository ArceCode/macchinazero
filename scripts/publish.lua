-- Validate and charge before publishing, all in one transaction. Reports
-- and moderator actions are separate from the publication path.
local p, op, now, user, id = ARGV[1], ARGV[2], tonumber(ARGV[3]), ARGV[4], ARGV[5]
local call = redis.call
local item = p..'i:'..id
local account = p..'u:'..user
local linkWindow = 86400
local function get(key, field) return call('HGET', key, field) end
local function index(name, rank) call('ZADD', p..name, rank, id) end

local function publish(root, parent, sub, author)
    -- Only committed posts get a sequence number for "Since last visit".
    local seq = call('INCR', p..'published')
    call('HSET', item, 'status', 'live', 'time', now, 'seq', seq)
    if id == root then
        local link = get(item,'duplicate')
        if link then call('SET',p..'url:'..link,id,'EX',linkWindow) end
        local top = feedKey('top',sub)
        index(feedKey('new',sub),seq)
        indexDomain(p,id,seq,ARGV[15])
        indexTopics(p,id,seq,ARGV[17] or '',ARGV[18] or '',ARGV[19] == '1')
        updateDirectory(p,sub,now-directoryLifetime)
        index(top,now)
        recordFront(p,top,id,now)
        invalidateStories(p,sub)
        invalidateFeed(p,'sitemap')
        for word in string.gmatch(get(item,'terms') or '', '%S+') do
            index('word:'..word, seq)
            call('ZREMRANGEBYRANK',p..'word:'..word,0,-5001)
        end
        call('HDEL',item,'terms')
    else
        index('thread:'..root,seq)
        indexComment(p,id,root,parent,sub,author,seq,true)
    end
    if not string.match(author, '^ghost%-') then
        index('by:'..author, seq)
        index((id == root and 'by-stories:' or 'by-comments:')..author, seq)
        call('HINCRBY', p..'u:'..author, 'accepted', 1)
        if id == root then call('HINCRBY',p..'u:'..author,'stories',1) end
    end
    return 'live'
end

-- A lookup from the low-balance form can never create a story, even
-- if the account received more streetcred while the form was open.
local function recentLink(sub,hash)
    local prior = call('GET',p..'url:'..sub..':'..hash)
    local legacy, verified = ARGV[#ARGV-1], ARGV[#ARGV]
    local checkURL = not prior and verified == ''
    if not prior and legacy ~= '' then
        prior = call('GET',p..'url:'..legacy)
        if verified ~= '' and prior ~= verified then return end
    end
    if not prior then return end
    local key = p..'i:'..prior
    if get(key,'sub') ~= sub or now-tonumber(get(key,'time')) >= linkWindow then return end
    if checkURL and visible(p,key) then return 'verify:'..prior end
    -- A merge can itself be merged or removed. Never charge for a
    -- different URL, and bound the work of following redirects in Redis.
    local unavailable = '!This discussion is no longer available. You haven’t been charged.'
    for i = 1,8 do
        local into = get(key,'into')
        if not into then break end
        prior, key = into, p..'i:'..into
    end
    if not visible(p,key) then return unavailable end
    return 'duplicate:'..prior
end

if op == 'lookup' then
    return recentLink(ARGV[5],ARGV[6]) or 'absent'
end
if op ~= 'submit' then return '!Unknown submission operation.' end
local root, parent, sub, duplicate, ticket, alias = unpack(ARGV, 6)
local story = root == id
local anonymous = alias ~= ''
-- Go computes the tier from normalized text, never from the form's quote.
local price = story and assert(tonumber(ARGV[13])) or 1
if anonymous and not string.match(alias, '^ghost%-[0-9a-f]+$') then
    return '!Invalid anonymous submission.'
end
local author = anonymous and alias or user
local bot = user ~= '' and get(account,'bot') == '1'
if bot and (not story or anonymous or duplicate == '') then return '!A bot can only publish links.' end
local botLinks, botLink = p..'bot-links', duplicate
-- The ordinary duplicate window lasts a day, but feeds repeat old entries.
if bot and call('ZSCORE',botLinks,botLink) then return 'seen' end
if story then
    if sub ~= '' and not call('ZSCORE', p..'subs', sub) then return '!Choose an open community.' end
    if duplicate ~= '' then
        local prior = recentLink(sub,duplicate)
        local reviewed = ARGV[16]
        if prior then
            -- Only a confirmed resubmission of this exact discussion revision
            -- can pass. Replacement, edits and concurrent retries get a fresh
            -- review. A refusal or legacy URL check must always propagate.
            local target = string.match(prior,'^duplicate:(%d+)$')
            if bot and target then call('ZADD',botLinks,now,botLink) end
            if reviewed == '' or not target or reviewed ~= target..':'..(get(p..'i:'..target,'version') or '0') then
                return prior
            end
        elseif reviewed ~= '' then
            return '!The original link has expired. Review your story before submitting again.'
        end
        duplicate = sub..':'..duplicate
    end
else
    if get(p..'i:'..root,'status') ~= 'live' or get(p..'i:'..parent,'root') ~= root
        or get(p..'i:'..parent,'status') ~= 'live' then
        return '!The parent is unavailable.'
    end
    -- A stale reply form may arrive while a retired author's work is
    -- queued for cleanup. Never re-create that member's inbox.
    for _,target in ipairs({root,parent}) do
        if not visibleAuthor(p,p..'i:'..target) then
            return '!The parent is unavailable.'
        end
    end
    sub = get(p..'i:'..root,'sub')
    -- Pinned feedback threads stay open. Check the current placement at
    -- publication so an unpin also closes a stale reply form.
    if now - tonumber(get(p..'i:'..root,'time')) >= discussionWindow(p..'i:'..root)
        and get(p..'pins',feedKey('top',sub)) ~= root then
        return '!This discussion is closed.'
    end
end

local photos = story and ARGV[20] or ''
local uploads = photoNames(photos)
if photos ~= '' then
    if ARGV[19] ~= '1' or anonymous then return '!Only trip reports can have photos.' end
    if not photosReady(p,uploads,now) then return '!Your photos expired. Add them again.' end
end

local track = story and ARGV[21] or ''
if track ~= '' then
    if ARGV[19] ~= '1' or anonymous then return '!Only trip reports can have a track.' end
    if not photosReady(p,trackNames(track),now) then return '!Your track expired. Add it again.' end
end

if user ~= '' and barred(p,user,sub,now) then return restriction end
if ticket ~= '' then
    -- Honor outstanding passes once, without a second charge.
    if user ~= '' or not anonymous then return '!Invalid anonymous submission.' end
    if not call('SET', p..'used:'..ticket, 1, 'NX', 'EX', 2678400) then return '!Pass already spent.' end
else
    local created = get(account,'created')
    if not created then return '!Sign in first.' end
    local founder = get(account,'founder') == '1'
    local cost = bot and 0 or anonymous and 12 or price
    local balance = tonumber(get(account,'balance'))
    if balance < cost then return '!Not enough streetcred.' end
    if bot then
        local daily = p..'story:'..user..':'..math.floor(now/86400)
        if tonumber(call('GET',daily) or 0) >= botDailyCap then return 'limit' end
        call('INCR',daily)
        call('EXPIRE',daily,86400)
        call('ZADD',botLinks,now,botLink)
        call('ZREMRANGEBYRANK',botLinks,0,-50001)
    elseif not founder then
        local limit = story and 4 or 60
        local kind = story and 'story:' or 'comment:'
        local daily = p..kind..user..':'..math.floor(now/86400)
        if tonumber(call('GET', daily) or 0) >= limit then return '!Daily posting limit reached. Try again tomorrow.' end
        local cooldown, seconds = p..'cool:'..kind..user, story and 600 or 30
        if not call('SET',cooldown,1,'NX','EX',seconds) then
            -- TTL rounds to the nearest second. Allow for the fractional
            -- remainder without ever extending the actual posting window.
            local wait = math.min(seconds,call('TTL',cooldown)+1)
            return 'cooldown:'..math.max(1,wait)
        end
        call('INCR', daily)
        call('EXPIRE', daily, 86400)
    end
    if anonymous then
        -- No item reference or exact posting time in the private receipt
        -- or mining activity marker. Never move a later marker backwards.
        local day = now - now%86400
        change(p,day,user,-cost,'anonymous')
        if tonumber(get(account,'active') or created) < day then
            call('HSET',account,'active',day)
        end
    else
        if cost > 0 then change(p,now,user,-cost,story and 'story' or 'comment',id) end
        call('HSET',account,'active',now)
    end
end
if duplicate ~= '' then
    call('HSET', item, 'duplicate', duplicate)
end
-- Mark at publication. Absence means the earlier deletion promise still
-- applies, even for an old comment edited or moved after the change.
if not story and not anonymous then call('HSET',item,'archive',1) end
call('HSET', item, 'root', root, 'parent', parent, 'author', author, 'sub', sub, 'time', now)
if story then
    call('HSET', item, 'terms', ARGV[12])
    if ARGV[19] == '1' then call('HSET',item,'trip',1) end
    if photos ~= '' then linkPhotos(p,item,uploads,photos) end
    if track ~= '' then linkTrack(p,item,track) end
    if ARGV[14] ~= '' then
        call('SET',item..':article',ARGV[14])
        call('HSET',item,'article',1)
        if not anonymous then call('HSET',item,'story_paid',price) end
    end
end
return publish(root, parent, sub, author)
