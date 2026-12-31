-- 2026-12-31 每日大赛列表排序键落索引（sort_ts / source_id_num 生成列 + idx_web_post_sort）
-- 为什么加：列表 selectPage 的 ORDER BY 是表达式
--     coalesce(published_full, cast(published_ts as datetime), '1970-01-01') desc, cast(source_id as unsigned) desc, id asc
--   任何索引都吃不上 → EXPLAIN 显示 Using filesort，63,735 行全排序 364ms（热缓存）；刷新时还和 facets / featured / pinned
--   的十几条查询并发抢 MySQL，慢到 1s+（logs/sys-error.log 16:50:52-54）。
--   把两个排序表达式落成 STORED 生成列 + 降序复合索引 (source, sort_ts desc, source_id_num desc, id asc)，
--   mapper 的 ORDER BY 换成 t.sort_ts / t.source_id_num 即可走索引顺序、limit 24 只读 24 行。
-- 谁在用：QTools/qtools-tool/src/main/resources/mapper/tool/ToolWebPostMapper.xml
--   selectPage（列表主查询）、countBefore（按锚点算偏移，排序键必须和列表一致）、selectWarmLatestIds。
--   WebPostController.facets() 里 selectDateCounts / countDated 的 SQL 改写见同提交（不需要新列）。
-- 幂等：tool_web_post 已有 sort_ts 列就整段跳过（换壳全程 no-op）。
--
-- 【换壳原因】tool_web_post 有 STORED 生成列 + 全文索引 ft_web_text(ngram)：ADD COLUMN ... INSTANT 被拒（ERROR 1845），
--   普通 ALTER 要重建全文索引（实测 68 分钟）。照 2026-11-24-archive.sql 的配方：
--   空壳 → 摘全文索引 → 加列/加索引 → 灌数 → 副本建全文索引(ngram) → 核对 → 换名。
-- 【窗口】灌数约 20s + 建全文索引约 80s：期间建议停 watchdog + java + sidecar，避免换名前后的写入丢在旧表。
-- 【换名】第 9 步默认注释掉：人工核对第 8 步 old/new 两行数字一致后再执行。
use qtools;
set session group_concat_max_len = 1000000;

-- 已经加过就什么都不做
set @need := (select count(*) = 0 from information_schema.columns
              where table_schema = 'qtools' and table_name = 'tool_web_post' and column_name = 'sort_ts');

-- 1) 干净起点（上次跑到一半的副本直接丢掉，里面没有独家数据）
set @s := if(@need, 'drop table if exists tool_web_post_swap', 'select ''skip''');
prepare st from @s; execute st; deallocate prepare st;

-- 2) 空壳：结构照抄（含生成列；生成列不会复制数据，灌数时排除）
set @s := if(@need, 'create table tool_web_post_swap like tool_web_post', 'select ''skip''');
prepare st from @s; execute st; deallocate prepare st;

-- 3) 先摘全文索引：带全文索引灌数慢到不可用
set @has_ft := (select count(*) from information_schema.statistics
                 where table_schema = 'qtools' and table_name = 'tool_web_post_swap'
                   and index_name = 'ft_web_text');
set @s := if(@need and @has_ft > 0, 'alter table tool_web_post_swap drop index ft_web_text', 'select ''skip''');
prepare st from @s; execute st; deallocate prepare st;

-- 4) 两个排序生成列 + 降序复合索引 + 精选/置顶小索引（sort_ts 可引用前面已定义的生成列 published_ts）
--    idx_web_post_featured：featured_kind='home' 只有 18 条 / 'pinned' 3 条；没有它时精选带查询扫 uk_web_post 63k 行（~440ms）
set @s := if(@need,
  concat('alter table tool_web_post_swap ',
         'add column sort_ts datetime generated always as (coalesce(published_full, cast(published_ts as datetime), cast(''1970-01-01'' as datetime))) stored comment ''列表排序键：coalesce(published_full, published_ts, 1970-01-01)（生成列，勿手写）'', ',
         'add column source_id_num bigint unsigned generated always as (cast(source_id as unsigned)) stored comment ''排序键：源站 id 数值化（生成列，勿手写）'', ',
         'add index idx_web_post_sort (source, sort_ts desc, source_id_num desc, id asc), ',
         'add index idx_web_post_featured (source, featured_kind)'),
  'select ''skip''');
prepare st from @s; execute st; deallocate prepare st;

-- 5) 灌数据：列清单必须排除生成列（published_ts / sort_ts / source_id_num），否则 ERROR 3105
set @ins := (select group_concat(concat('`', column_name, '`') order by ordinal_position)
             from information_schema.columns
             where table_schema = 'qtools' and table_name = 'tool_web_post'
               and (generation_expression is null or generation_expression = ''));
set @s := if(@need, concat('insert into tool_web_post_swap (', @ins, ') select ', @ins, ' from tool_web_post'), 'select ''skip''');
prepare st from @s; execute st; deallocate prepare st;

-- 6) 副本重建全文索引（ngram 必须带，否则中文 match 命中掉到 0）
set @has_ft2 := (select count(*) from information_schema.statistics
                  where table_schema = 'qtools' and table_name = 'tool_web_post_swap'
                    and index_name = 'ft_web_text');
set @s := if(@need and @has_ft2 = 0, 'alter table tool_web_post_swap add fulltext key ft_web_text (title, content_text) with parser ngram', 'select ''skip''');
prepare st from @s; execute st; deallocate prepare st;

-- 7) 核对：两行数字必须完全一致再执行第 9 步换名
set @s := if(@need,
  concat('select ''old'' as side, count(*) as ', char(96), 'rows', char(96), ', sum(id) as id_sum, ',
         'sum(length(content_text)) as text_len, sum(crc32(coalesce(title, ''''))) as title_crc from tool_web_post ',
         'union all ',
         'select ''new'' as side, count(*) as ', char(96), 'rows', char(96), ', sum(id) as id_sum, ',
         'sum(length(content_text)) as text_len, sum(crc32(coalesce(title, ''''))) as title_crc from tool_web_post_swap'),
  'select ''sort_ts 列已存在，无需迁移'' as note');
prepare st from @s; execute st; deallocate prepare st;

-- 8) 换名后自检三条（人工执行）：
--    select count(*) from tool_web_post;
--    select count(*) from tool_web_post where match(title, content_text) against('心梗' in boolean mode);
--    show index from tool_web_post where Key_name in ('ft_web_text','idx_web_post_sort');
--    三条都过再删旧表： drop table tool_web_post_old20261231;
--
-- 9) 换名（默认注释，核对完第 7 步再单独执行）：
--    rename table tool_web_post to tool_web_post_old20261231,
--                 tool_web_post_swap to tool_web_post;

-- 10) 补 idx_web_post_featured（独立于 @need）：sort_ts 已存在但本索引缺时补上（2026-12-31 本机就是先在 swap 里漏了它，事后补）
set @idx := (select count(*) from information_schema.statistics
             where table_schema = 'qtools' and table_name = 'tool_web_post' and index_name = 'idx_web_post_featured');
set @s := if(@idx = 0, 'alter table tool_web_post add index idx_web_post_featured (source, featured_kind), algorithm=inplace, lock=none', 'select ''skip''');
prepare st from @s; execute st; deallocate prepare st;
