-- Whether the upstream announced capabilities.tools.listChanged at the last successful
-- synchronisation that learned its protocol (design Part H; null = not known). The watcher
-- (UPSTREAM_WATCH) follows only servers where it is true.
alter table catalog.servers add column tools_list_changed boolean;
