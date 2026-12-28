-- News proposed by a script, waiting for a Home moderator. "drafts" is scored
-- by deadline, so expired drafts leave the page without a cleanup job.
local p, op, now = ARGV[1], ARGV[2], tonumber(ARGV[3])
local call = redis.call
local queue, rejected = p..'drafts', p..'drafts-rejected'

local function outcome(key)
    local state, story, expires = unpack(call('HMGET',key,'state','story','expires'))
    if state == 'publishing' then state = 'pending' end
    if state == 'pending' and tonumber(expires) <= now then state = 'expired' end
    return state..':'..(story or 0)
end

if op == 'add' then
    local bot, hash, expires, forget = ARGV[4], ARGV[5], tonumber(ARGV[6]), ARGV[7]
    local link = p..'draft-link:'..hash
    local known = call('GET',link)
    if known and call('EXISTS',p..'draft:'..known) == 1 then return outcome(p..'draft:'..known) end
    if call('ZSCORE',p..'bot-links',hash) then return 'duplicate' end
    if expires <= now then return 'expired' end
    call('ZREMRANGEBYSCORE',queue,'-inf',now)
    if call('ZCARD',queue) >= tonumber(ARGV[8]) then return 'full' end
    local id = call('INCR',p..'draft-seq')
    local key = p..'draft:'..id
    call('HSET',key,'state','pending','version',1,'bot',bot,'hash',hash,'expires',expires,
        'title',ARGV[9],'url',ARGV[10],'summary',ARGV[11],'theme',ARGV[12],'zone',ARGV[13],
        'source',ARGV[14],'original',ARGV[15],'notice',ARGV[16],'credit',ARGV[17],'link_only',ARGV[18])
    call('EXPIREAT',key,forget)
    call('SET',link,id,'EXAT',forget)
    call('ZADD',queue,expires,id)
    return 'pending'
end

if op == 'finish' then
    local id, version, state, story = ARGV[4], ARGV[5], ARGV[6], ARGV[7]
    local key = p..'draft:'..id
    if call('HGET',key,'state') ~= 'publishing' or call('HGET',key,'version') ~= version then return 'late' end
    call('HSET',key,'state',state)
    if state ~= 'pending' then
        call('HSET',key,'story',story)
        call('ZREM',queue,id)
    end
    return 'ok'
end

-- Check the role again here. It may have changed since the page was opened.
local user, id, version = ARGV[4], ARGV[5], ARGV[6]
if barred(p,user,'',now) then return restriction end
if not moderates(p..'u:'..user,'') then return '!Only Home moderators can manage drafts.' end
local key = p..'draft:'..id
local state, current, expires, claimed = unpack(call('HMGET',key,'state','version','expires','claimed'))
if not state then return '!This draft is no longer available.' end

if op == 'restore' then
    if state ~= 'rejected' then return '!Another moderator has already handled this draft.' end
    call('HSET',key,'state','pending','expires',ARGV[7])
    call('HINCRBY',key,'version',1)
    call('EXPIREAT',key,ARGV[8])
    call('SET',p..'draft-link:'..call('HGET',key,'hash'),id,'EXAT',ARGV[8])
    call('ZREM',rejected,id)
    call('ZADD',queue,ARGV[7],id)
    return 'ok'
end

local open = state == 'pending' or state == 'publishing' and tonumber(claimed) + 60 <= now
if not open then return '!Another moderator has already handled this draft.' end
if tonumber(expires) <= now then return '!This draft is no longer available.' end
if current ~= version then return '!This draft has changed. Reload the page.' end

if op == 'reject' then
    call('HSET',key,'state','rejected')
    call('HINCRBY',key,'version',1)
    call('ZREM',queue,id)
    call('ZADD',rejected,now,id)
    call('ZREMRANGEBYRANK',rejected,0,-101)
    return 'ok'
end
if op == 'claim' then
    call('HSET',key,'state','publishing','claimed',now,'title',ARGV[7],'summary',ARGV[8],'theme',ARGV[9],'zone',ARGV[10])
    return call('HGET',key,'bot')..':'..call('HINCRBY',key,'version',1)
end
return '!Unknown decision.'
