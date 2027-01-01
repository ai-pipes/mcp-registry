import { formatCount } from '@/lib/count.ts';
import { yamlString } from '@/lib/frontMatter.ts';
import { plural } from '@/lib/plural.ts';

const inDays = (days: number) =>
  days < 1 ? 'in less than a day' : `in ${days} ${plural(days, { one: 'day', other: 'days' })}`;

/** "6 of them because", for `n` of the `failed` calls. */
const because = (n: number, failed: number) => {
  if (n < failed) return `${formatCount(n)} of them because`;
  return failed === 1 ? 'Because' : 'All of them because';
};

/** "Jira", "Jira and Linear", "Jira, Linear, Sentry and 2 more". */
const several = (names: string[]) => {
  if (names.length < 2) return names.join('');
  const last = names.length > 3 ? `${names.length - 3} more` : names.at(-1);
  return `${names.slice(0, Math.min(3, names.length - 1)).join(', ')} and ${last}`;
};

/** "24 servers", "24 servers and 39 people", "24 servers, 39 people and 5 service accounts". */
const listed = (parts: string[]) =>
  parts.length < 2 ? parts.join('') : `${parts.slice(0, -1).join(', ')} and ${parts.at(-1)}`;

const didNotWork = (n: number) => `${formatCount(n)} did not work`;

const folderCounts = (skills: number, subagents: number, and: string) =>
  `${formatCount(skills)} ${plural(skills, { one: 'skill', other: 'skills' })}${and}${formatCount(subagents)} ${plural(subagents, { one: 'subagent', other: 'subagents' })}`;

/** What is in a folder, without what there is none of. */
const folderContents = (skills: number, subagents: number, archived: number) =>
  listed([
    ...(skills > 0
      ? [`${formatCount(skills)} ${plural(skills, { one: 'skill', other: 'skills' })}`]
      : []),
    ...(subagents > 0
      ? [`${formatCount(subagents)} ${plural(subagents, { one: 'subagent', other: 'subagents' })}`]
      : []),
    ...(archived > 0
      ? [`${formatCount(archived)} archived ${plural(archived, { one: 'item', other: 'items' })}`]
      : []),
  ]);

/** Why a folder is not offered to move into. */
const NOT_OFFERED = {
  notReviewer: 'you do not review there',
  ownVersion: 'you wrote the current version',
};

/** Why a version that waits can only be rejected. */
const madeFrom = (base: number, current: number) =>
  `made ${base === 0 ? 'before anything was published' : `from version ${base}`}, and version ${current} is published now.`;

const rulesGroups = (n: number, names: string) =>
  `${plural(n, { one: 'Group', other: 'Groups' })} ${names}`;

const membersOf = (groups: string[]) =>
  `Members of the ${plural(groups.length, { one: 'group', other: 'groups' })} ${groups.join(', ')}`;

/** What is said of the secret a server keeps for everyone; `what` names it. */
const secretTexts = (what: string) => ({
  saved: `The ${what} is saved`,
  onlySettings: `The settings are saved, but the ${what} is not`,
  /** It was sent alone. */
  notSaved: `The ${what} you typed is not saved`,
  /** The answer was lost: it may be stored. */
  settingsAndMaybe: `The settings are saved, but the gateway did not confirm the ${what}`,
  maybe: `The gateway did not confirm the ${what}`,
  noneSaved: `The server had no saved ${what} when this page asked again. Enter it again and save.`,
  notKnown: `The ${what} you typed may or may not be saved. To be sure, enter it again and save.`,
  notSent: `The ${what} you typed was not sent`,
  movedMeanwhile: `Somebody else changed where the ${what} goes, so the one you typed was not sent. Enter it again if it is meant for the new place.`,
});

/** Every user-facing string of the web UI (the UI is English-only). */
export const strings = {
  app: {
    title: 'MCP Registry',
    version: (v: string) => `v${v}`,
  },
  common: {
    close: 'Close',
    loading: 'Loading…',
    notifications: 'Notifications',
    save: 'Save',
    saving: 'Saving…',
    cancel: 'Cancel',
    yes: 'Yes',
    no: 'No',
    never: 'never',
    empty: '—',
    tryAgain: 'Try again',
  },
  /** Filters and pages of every list. */
  list: {
    filters: 'Search and filters',
    clear: 'Clear',
    pages: 'Pages',
    results: 'Results',
    range: (from: number, to: number, total: number) =>
      `${formatCount(from)}–${formatCount(to)} of ${formatCount(total)}`,
    count: (n: number, noun: string) => `${n} ${noun}`,
    previous: 'Previous',
    next: 'Next',
  },
  /** What the logs share: the call log and the audit. */
  log: {
    time: 'Time',
    anyTime: 'Any time',
    last24Hours: 'Last 24 hours',
    last7Days: 'Last 7 days',
    chooseDates: 'Choose dates',
    from: 'From',
    to: 'To',
    toBeforeFrom: 'Must not be before From',
    newer: 'Newer',
    older: 'Older',
    page: (n: number) => `Page ${n}`,
    records: (n: number) => `${n} ${plural(n, { one: 'record', other: 'records' })}`,
    search: 'Search',
    nothingFound: 'Nothing found',
    clearFilters: 'Clear filters',
    pageFailed: 'The page you asked for could not be loaded',
    anyone: 'Anyone',
    /** A name that several have. */
    withDetail: (name: string, detail: string) => `${name} (${detail})`,
  },
  /** The calls of seven days: one person's on Home, everybody's on Overview. */
  week: {
    title: 'Last 7 days',
    calls: (n: number) => plural(n, { one: 'call', other: 'calls' }),
    didNotWork: 'did not work',
    days: 'Calls by day',
    today: 'Today',
    day: (day: string, calls: number, failed: number) =>
      `${day}: ${formatCount(calls)} ${plural(calls, { one: 'call', other: 'calls' })}${failed > 0 ? `, ${didNotWork(failed)}` : ''}`,
  },
  theme: {
    label: 'Theme',
    system: 'System',
    light: 'Light',
    dark: 'Dark',
  },
  nav: {
    label: 'Navigation',
    openMenu: 'Open menu',
    menu: 'Menu',
    skip: 'Skip to content',
    account: (name: string) => `${name}, account`,
    mode: 'Mode',
    skills: 'Skills',
    subagents: 'Subagents',
    folders: 'Folders',
    reviews: 'Reviews',
    mySkills: 'My skills',
    servers: 'Servers',
    users: 'People',
    serviceAccounts: 'Service accounts',
    groups: 'Groups',
    calls: 'Call log',
    audit: 'Audit',
    logout: 'Sign out',
    roleAdmin: 'admin',
    roleMember: 'member',
    modes: { work: 'My work', manage: 'Manage' },
    home: 'Home',
    overview: 'Overview',
    tools: 'Tools',
    library: 'Library',
    agents: 'My agents',
    people: 'People',
    teamSkills: 'Team skills',
    activity: 'Activity',
    toSignInAgain: (section: string, count: string) => `${section}, ${count} to sign in again`,
    waiting: (section: string, count: string) => `${section}, ${count} waiting`,
  },
  artifacts: {
    submittedForReview: 'Sent for review',
    archivedBadge: 'Archived',
    /** Of a version whose author is not known. */
    unknownAuthor: 'unknown user',
    kinds: {
      skill: {
        one: 'skill',
        many: 'skills',
        title: 'Skills',
        description:
          'How your team does things, written down for agents. They find these by themselves when a task needs one; the ones you add they get at once.',
        create: 'New skill',
        notFound: 'Skill not found',
        browse: 'Browse skills',
        openOne: 'Open the skill',
        failed: 'The skill could not be loaded',
        empty: 'No skills yet',
        emptyHint: 'Skills that are open to you appear here.',
      },
      subagent: {
        one: 'subagent',
        many: 'subagents',
        title: 'Subagents',
        description:
          'Ready-made helpers that an agent can call for one kind of work. They run on your computer, so you install them there.',
        create: 'New subagent',
        notFound: 'Subagent not found',
        browse: 'Browse subagents',
        openOne: 'Open the subagent',
        failed: 'The subagent could not be loaded',
        empty: 'No subagents yet',
        emptyHint: 'Subagents that are open to you appear here.',
      },
    },
    list: {
      search: 'Describe what you need',
      submit: 'Search',
      folder: 'Folder',
      allFolders: 'All folders',
      archivedFolder: (name: string) => `${name} (archived)`,
      state: 'State',
      active: 'Active',
      states: { archived: 'Archived', all: 'Active and archived' },
      noun: (n: number, kind: 'skill' | 'subagent') =>
        plural(
          n,
          kind === 'skill'
            ? { one: 'skill', other: 'skills' }
            : { one: 'subagent', other: 'subagents' },
        ),
      /** The server does not say how many there are in all. */
      shown: (n: number, noun: string) => `${n} ${noun} shown`,
      found: (n: number, noun: string) =>
        `${n} ${noun} found${n > 0 ? ', the best match first' : ''}. Search looks only at what is published and active.`,
      more: 'Show more',
      failed: (many: string) => `The ${many} could not be loaded`,
      moreFailed: (many: string) => `More ${many} could not be loaded`,
      stale: 'This list may be out of date',
      nothingFound: 'Nothing found',
      nothingFoundHint: 'Nothing matches the search and filters.',
      clearFilters: 'Clear filters',
      waits: 'Waits for the first review',
      notPublished: 'Not published',
      version: (n: number) => `Version ${n}`,
      updated: 'Updated',
      install: 'Install one from your terminal:',
      installThis: 'Install it from your terminal:',
      copyCommand: 'Copy the command',
      installsInto: (dir: string) =>
        `Goes into ${dir} of the project you are in; add -g for all your projects.`,
      cursorTakes: 'For Cursor the installer takes only subagents that may use every tool.',
      cursorTools:
        "Cursor does not keep to a subagent's list of tools: this one would get more than its author allowed, so the installer refuses it for Cursor.",
      cursorName: (slug: string) =>
        `Cursor would take ${slug} for an agent of its own, so the installer refuses it for Cursor.`,
      opencodeTools:
        'This subagent has a list of tools: if OpenCode does not know one of them, the installer refuses the subagent and names that tool.',
      noInstaller:
        'The installer does not know other agents. If yours keeps subagents in a folder, open one here, press “Copy the text” or “Download” and put the file there. If a model, tools or skills are named at its top, write them the way your agent expects, as far as it can take them.',
      /** On the page of the subagent, whose text is under it. */
      noInstallerForThis:
        'The installer does not know other agents. Copy the text below into a file where yours keeps its subagents. If a model, tools or skills are named at its top, write them the way your agent expects, as far as it can take them.',
      installsIntoCodex:
        'Goes into .codex/agents of the project you are in, and Codex reads it there only if you trust the project; add -g for all your projects.',
      codexTakes: 'Codex takes only subagents that may use every tool.',
      codexTools:
        'Codex cannot limit the tools of one agent: this one would get more than its author allowed, so the installer refuses it for Codex.',
      codexName: (slug: string) =>
        `Codex has an agent of its own called ${slug}, which this one would replace, so the installer refuses it for Codex.`,
      mine: {
        failed: 'What your agents get could not be loaded, so nothing can be added here now',
        stale: 'What your agents get may be out of date, so nothing can be added here now',
        get: 'Your agents get it',
        required: 'Required',
        from: (folder: string) => `From ${folder}`,
        add: 'Add',
        addAria: (name: string) => `Add ${name}`,
        remove: 'Remove',
        removeAria: (name: string) => `Remove ${name}`,
      },
    },
    /** The page of one, and what is around its history. */
    page: {
      stale: 'This page may be out of date',
      notFoundHint: 'It does not exist or is not open to you.',
      tabs: {
        label: 'Parts of this page',
        contents: 'Contents',
        history: 'History',
        access: 'Access',
      },
      /** Of a skill that agents can get. */
      set: {
        failed: 'Whether your agents get it could not be loaded, so it cannot be added here now',
        stale: 'Whether your agents get it may be out of date, so it cannot be added here now',
      },
      /** Of one that they do not get now. */
      added: {
        failed: 'Whether you added it could not be loaded',
        stale: 'Whether you added it may be out of date',
      },
      rights: {
        failed: 'What you may do here could not be loaded',
        stale: 'What you may do here may be out of date',
      },
      folderArchived: {
        skill: (folder: string) =>
          `The folder ${folder} is archived: agents do not get what is in it.`,
        subagent: (folder: string) =>
          `The folder ${folder} is archived: this subagent cannot be installed.`,
      },
      folderFrozen: 'Nothing here can be changed until an administrator restores the folder.',
      archived: {
        skill: 'This skill is archived: agents do not get it.',
        subagent: 'This subagent is archived: it cannot be installed.',
      },
      oldVersion: (n: number) => `This is version ${n}`,
      agentsGet: (n: number) => `Agents get version ${n}.`,
      currentIs: (n: number) => `The current one is version ${n}.`,
      oldArchived: {
        skill: 'It is archived: agents do not get it.',
        subagent: 'It is archived: it cannot be installed.',
      },
      oldFolderArchived: {
        skill: 'Its folder is archived: agents do not get it.',
        subagent: 'Its folder is archived: it cannot be installed.',
      },
      changedSince: 'What changed since',
      restoreIt: 'Restore it',
      toCurrent: 'To the current one',
      versionNotFound: 'No such version',
      versions: (slug: string, last: number) =>
        last === 1 ? `${slug} has only version 1.` : `${slug} has versions 1 to ${last}.`,
      versionFailed: 'The version could not be loaded',
      notPublished: 'Nothing is published yet',
      firstWaits: 'The text appears here once the first version is approved.',
      /** Another one may wait: only its author and the reviewers are told. */
      nothingWaits: 'No version that you can see waits for review.',
      /** To the author of a rejected version, whom the bar above tells the rest. */
      textKept: 'Your text is kept',
      sendAgain: 'Change it and send it again.',
    },
    about: {
      title: 'About',
      folder: 'Folder',
      version: 'Version',
      author: 'Written by',
      updated: 'Updated',
      changes: 'Changes',
      reviewed: 'Are reviewed first',
      atOnce: 'Go live at once',
      seenBy: 'Seen by',
      seenBeforePublished:
        'Only its authors, the reviewers and administrators until it is published',
      source: 'Imported from',
      commit: 'commit',
    },
    actions: {
      edit: 'Edit',
      archive: 'Archive',
      archiveTitle: (name: string) => `Archive ${name}?`,
      archiveHint: {
        skill:
          'Agents stop getting it, and it leaves the list and the search. You can restore it later, with its history.',
        subagent:
          'It leaves the list and can no longer be installed. Copies already on computers stay. You can restore it later, with its history.',
        unpublished: 'It leaves the list. You can restore it later.',
      },
      archived: (name: string) => `${name} archived`,
      restore: 'Restore',
      restoreTitle: (name: string) => `Restore ${name}?`,
      restoreHint: {
        skill: 'It is back in the list, and agents can get it again.',
        subagent: 'It is back in the list and can be installed again.',
        unpublished: 'It is back in the list.',
      },
      restored: (name: string) => `${name} restored`,
      move: 'Move',
      moving: 'Moving…',
      moveTitle: (name: string) => `Move ${name}`,
      moveFolder: (from: string) => `From ${from} to`,
      noOtherFolders: 'There is no other folder you can move this into.',
      /** The folders one may publish into and not move to, each with its reason. */
      notOffered: (folders: { name: string; why: 'notReviewer' | 'ownVersion' }[]) =>
        `Not offered: ${folders.map(({ name, why }) => `${name}, because its changes are reviewed and ${NOT_OFFERED[why]}`).join('; ')}. An administrator can move it ${folders.length === 2 ? 'to either of them' : plural(folders.length, { one: 'there', other: 'to any of them' })}.`,
      foldersFailed: 'The folders could not be loaded, so it cannot be moved now',
      artifactFailed: (kind: 'skill' | 'subagent') =>
        `This ${kind} could not be loaded again, so it cannot be moved now`,
      moved: (folder: string) => `Moved to ${folder}`,
    },
    /** To the author of a rejected version. */
    rejected: {
      by: (reviewer: string, day: string) => `${reviewer} rejected your version on ${day}`,
      unknown: (day: string) => `Your version was rejected on ${day}`,
      noNote: 'They left no note.',
      publishedStays: 'What is published did not change.',
      nothingPublished: 'Nothing is published yet.',
      again: 'Change it and send again',
    },
    pending: {
      firstWaits: 'The first version waits for review',
      newWaits: 'A new version waits for review',
      /** Between the author and the day. */
      sentOn: 'sent it on',
      restoredFrom: (n: number) => `Restored from version ${n}.`,
      nobodyYet: 'Nobody gets it before a reviewer approves it.',
      currentStays: {
        skill: 'Agents keep the current one until a reviewer approves this.',
        subagent: 'The current one stays until a reviewer approves this.',
      },
      /** The same while it is not known who can approve it. */
      unknown: {
        nobodyYet: 'Nobody gets it before it is approved.',
        currentStays: {
          skill: 'Agents keep the current one until this is approved.',
          subagent: 'The current one stays until this is approved.',
        },
      },
      stale: 'It can no longer be approved:',
      staleWhy: (base: number, current: number) => `it was ${madeFrom(base, current)}`,
      read: 'Read it',
      changes: 'What changes',
      review: 'Review',
      withdraw: 'Withdraw',
      withdrawTitle: 'Withdraw this version?',
      withdrawHint:
        'It no longer waits for review, and you cannot open its text again. What is published now stays.',
      withdrawFirstHint:
        'It no longer waits for review, and you cannot open its text again. Nothing is published.',
      withdrawn: 'Version withdrawn',
    },
  },
  reviews: {
    title: 'Reviews',
    description:
      'New versions of skills and subagents that wait for your decision. Nobody gets one before it is approved.',
    all: 'All reviews',
    empty: 'Nothing waits for your review',
    emptyHint: 'New versions sent to the folders you review appear here.',
    failed: 'The versions that wait for you could not be loaded',
    search: 'Find by name, author or message',
    folder: 'Folder',
    allFolders: 'All folders',
    change: 'Change',
    allChanges: 'New and updates',
    changes: { new: 'New', update: 'Updates' },
    type: 'Type',
    allTypes: 'Skills and subagents',
    types: { skill: 'Skills', subagent: 'Subagents' },
    noun: (n: number) => plural(n, { one: 'version', other: 'versions' }),
    review: 'Review',
    /** What waits: something new, or an update of what. */
    row: {
      skill: {
        new: 'New skill',
        /** Something else has been published since. */
        first: 'First version',
        update: (base: number) => `Update of version ${base}`,
      },
      subagent: {
        new: 'New subagent',
        first: 'Subagent, first version',
        update: (base: number) => `Subagent, update of version ${base}`,
      },
    },
    onlyReject: 'Can only be rejected',
    you: '(you)',
    noMessage: 'No message',
    /** The page of one. */
    page: {
      failed: 'This version could not be loaded',
      openCurrent: 'Open the current version',
      /** A sentence with the folder, the author and the day between its parts. */
      sent: {
        new: (kind: 'skill' | 'subagent') => `A new ${kind}`,
        first: (kind: 'skill' | 'subagent') => `The first version of a ${kind}`,
        update: (base: number) => `An update of version ${base}`,
        to: 'for',
        by: 'sent by',
        on: 'on',
      },
      nothing: 'Nothing here waits for your review',
      nothingHint:
        'A version that was here has been decided on or withdrawn, or you may not see it any more.',
      replaced: (author: string) => `${author} sent a newer version while you were reading`,
      replacedHint: 'This is the newer one, with its own changes.',
      noteStays: 'Your note is still here.',
      /** Over what the server said about the version that was here before. */
      aboutEarlier: 'About the earlier version',
      stale: 'This version can no longer be approved',
      staleWhy: (base: number, current: number) => `It was ${madeFrom(base, current)}`,
      sendAgain: (author: string) =>
        `Reject it and ask ${author} to send it again: their text is kept.`,
      justReject: 'It can only be rejected.',
      sendOwnAgain: (how: 'reject' | 'withdraw') =>
        `Send your text again first: once you ${how} it, you cannot open it.`,
      unreviewed: (folder: string) => `${folder} does not ask for reviews now`,
      unreviewedHint:
        'Only an administrator can approve this version. If anything newer is published first, nobody can.',
      folderArchived:
        'This folder is archived. An administrator has to restore it before anyone can decide.',
      archived: (kind: 'skill' | 'subagent') =>
        `This ${kind} is archived. It has to be restored before anyone can decide.`,
      says: 'What the author says',
      noMessage: 'No message.',
      whatChanges: 'What changes',
      whatIsIn: 'What is in it',
    },
    /** What the person can do about it. */
    decision: {
      title: 'Your decision',
      becomes: {
        skill: (n: number) => `Approved, it becomes version ${n}, and agents get it at once.`,
        subagent: (n: number) => `Approved, it becomes version ${n}.`,
      },
      own: 'You wrote it. As an administrator you may approve it yourself.',
      ownLost: 'Rejected, it is lost: you cannot open its text again.',
      note: 'Note',
      noteFor: (author: string) => `Note for ${author}`,
      notePlaceholder: 'What to change, and why',
      noteHint: (left: number, author: string | undefined) =>
        `Optional. ${author === undefined ? '' : `${author} reads it if you reject the version. `}${left} characters left.`,
      unseen: 'You cannot approve what you have not seen. You can still reject it.',
      none: 'No decision now',
      noneWhy: {
        folder: () => 'The folder is archived.',
        artifact: (kind: 'skill' | 'subagent') => `The ${kind} is archived.`,
      },
      yours: 'You wrote this version',
      /** Who decides on it, as far as that is known. */
      yoursWaits: {
        reviewer: (folder: string) => `Someone else who reviews ${folder} decides on it.`,
        administrator: 'Only an administrator can approve it.',
        someone: 'Someone else has to approve it.',
        nobody: 'Nobody can approve it any more.',
      },
      reads: 'You do not review here',
      readsHint: {
        reviewer: 'You can read this version. A reviewer of the folder decides on it.',
        administrator: 'You can read this version. An administrator decides on it.',
      },
    },
    noteTooLong: 'The note is at most 2000 characters',
    approve: 'Approve',
    approving: 'Approving…',
    reject: 'Reject',
    rejecting: 'Rejecting…',
    approved: (n: number | null) => (n === null ? 'Version published' : `Version ${n} published`),
    rejected: 'Version rejected',
  },
  folders: {
    title: 'Folders',
    /** Who sees a folder, as far as somebody who may publish into it is told. */
    audience: { everyone: 'Visible to everyone', restricted: 'Restricted' },
    choose: 'Choose a folder…',
    list: {
      description:
        'A folder decides who sees what is in it. Follow one, and your agents get every skill in it, new ones too.',
      search: 'Find a folder',
      following: 'Following',
      anyFollowing: 'Followed or not',
      followingOptions: { yes: 'You follow', no: 'You do not follow' },
      state: 'State',
      active: 'Active',
      archived: 'Archived',
      noun: (n: number) => plural(n, { one: 'folder', other: 'folders' }),
      failed: 'The folders could not be loaded',
      stale: 'This list may be out of date',
      choicesFailed: 'What you follow could not be loaded, so nothing can be followed here now',
      choicesStale: 'What you follow may be out of date, so nothing can be followed here now',
      empty: 'No folders',
      emptyHint: 'No folder is open to you yet.',
      emptyArchived: 'No archived folders',
      counts: (skills: number, subagents: number) => folderCounts(skills, subagents, ', '),
      seenByEveryone: 'Seen by everyone',
      seenBySome: 'Seen by some groups and people',
      seenBy: (who: string) => `Seen by ${who}`,
      reviewed: 'Changes are reviewed',
      canPublish: 'You can publish here',
    },
    new: 'New folder',
    edit: 'Edit',
    editAria: (name: string) => `Edit ${name}`,
    archive: 'Archive',
    archiveAria: (name: string) => `Archive ${name}`,
    archiveTitle: (name: string) => `Archive ${name}?`,
    archiveDescription: (skills: number, subagents: number) =>
      `${folderCounts(skills, subagents, ' and ')} are archived with it, and agents stop getting them.`,
    archived: 'Folder archived',
    restore: 'Restore',
    restoreAria: (name: string) => `Restore ${name}`,
    restoreTitle: (name: string) => `Restore ${name}?`,
    restoreDescription:
      'What was in it stays archived: restore each skill and subagent on its own page.',
    restored: 'Folder restored',
    createTitle: 'New folder',
    createDescription:
      'Everything in a folder follows its rules: who sees it, who publishes, who approves.',
    createOpen:
      'A new folder is open to everyone. You set its rules on the next page, before you put anything in it.',
    notFound: 'Folder not found',
    notFoundHint: 'No folder has this address.',
    all: 'All folders',
    failed: 'The folder could not be loaded',
    stale: 'This page may be out of date',
    isArchived:
      'This folder is archived: agents do not get what is in it, and nothing in it can be changed.',
    editTitle: (name: string) => `Edit ${name}`,
    slugStays: (slug: string) => `The slug ${slug} cannot be changed.`,
    contents: {
      title: 'What is in it',
      skills: 'Skills',
      subagents: 'Subagents',
      /** Drafts are not counted. */
      nothing: 'Nothing published.',
      nothingBefore: 'At the last check: nothing published.',
      skillsAria: (n: number) =>
        `${formatCount(n)} ${plural(n, { one: 'skill', other: 'skills' })}`,
      subagentsAria: (n: number) =>
        `${formatCount(n)} ${plural(n, { one: 'subagent', other: 'subagents' })}`,
      archived: (n: number) => `${formatCount(n)} archived`,
    },
    use: {
      title: 'In use',
      given: 'Given out',
      waiting: 'Waiting for review',
      skills: (n: number) => `${formatCount(n)} ${plural(n, { one: 'skill', other: 'skills' })}`,
      versions: (n: number) =>
        `${formatCount(n)} ${plural(n, { one: 'version', other: 'versions' })}`,
      none: 'None',
      noneBefore: 'None at the last check',
      /** What waits in something archived is in no number. */
      noneWaits: 'None that can be reviewed now',
      noneWaitsBefore: 'None that could be reviewed at the last check',
      unknown: 'Not known',
      failed: 'This could not be loaded',
      stale: 'This may be out of date',
      /** Under a number of versions. */
      waitingArchived: 'Not counting what is archived here.',
      /** Of those given out. */
      unreached: (n: number) =>
        `${formatCount(n)} of them ${plural(n, { one: 'reaches', other: 'reach' })} nobody: archived, or nothing is published.`,
    },
    fields: { slug: 'Slug', name: 'Name', description: 'Description' },
    slugHint:
      'Lower-case letters, digits and hyphens, for addresses and commands. It cannot be changed later.',
    slugPlaceholder: 'data-science',
    slugInvalid: 'Use lower-case letters, digits and single hyphens, up to 64',
    slugTaken: 'A folder with this slug already exists',
    nameRequired: 'Enter a name',
    nameTooLong: 'At most 100 characters',
    descriptionRequired: 'Enter a description',
    descriptionTooLong: 'At most 1000 characters',
    noNul: 'Must not contain a NUL character',
    create: 'Create the folder',
    creating: 'Creating…',
    save: 'Save',
    saving: 'Saving…',
    created: 'Folder created',
    saved: 'Folder saved',
  },
  /** The shared access fieldset (`admin/access/AccessFieldset.tsx`): server access, the rules of a folder. */
  accessField: {
    all: 'Everyone',
    groupsOnly: 'Groups and people only',
    groups: 'Groups',
    groupsHint:
      'Pick a known group or type any group name from your identity provider and press Enter. Local groups start with local:.',
    people: 'People',
    peopleHint:
      'People and service accounts granted by name, whatever their groups. People managed by the identity provider through SCIM get access only from its groups.',
  },
  /** The rules of a folder: its page and the panel that changes them (`admin/folders`). */
  folderRules: {
    title: 'Rules',
    change: 'Change the rules',
    set: 'Set the rules',
    none: 'This folder has no rules yet',
    noneHint: 'Everyone who can sign in sees it and can publish into it, without a review.',
    noneHintArchived:
      'Everyone who can sign in sees it and, once it is restored, can publish into it, without a review.',
    admins: 'Administrators see and may do everything in every folder.',
    openPublishers:
      'Everyone who sees this folder can publish into it, and move and archive what is in it.',
    openPublishersArchived:
      'Once this folder is restored, everyone who sees it can publish into it, and move and archive what is in it.',
    titleOf: (folder: string) => `Rules of ${folder}`,
    onlySome: 'Only some groups and people',
    seesHint: 'Nobody else sees the folder or what is in it, except administrators.',
    publishesHint: 'They also have to see the folder.',
    approvesAllHint: 'Not their own versions.',
    approvesSomeHint: 'Not their own versions. They also have to see the folder.',
    whoRequired: 'Choose at least one group or person',
    groupNul: 'Group names must not contain a NUL character',
    opensTitle: 'Everyone will see what is in it',
    opensTitleEmpty: 'Everyone will see this folder',
    opens: {
      with: (skills: number, subagents: number, archived: number) =>
        `Now only some groups and people see its ${folderContents(skills, subagents, archived)}.`,
      empty: 'Nothing is published in it now. Everyone will see what is published in it later.',
    },
    /** The same when the latest could not be loaded. */
    opensBefore: {
      with: (skills: number, subagents: number, archived: number) =>
        `At the last check only some groups and people saw its ${folderContents(skills, subagents, archived)}.`,
      empty:
        'At the last check nothing was published in it. Everyone will see what is published in it.',
    },
    tickGone: 'What is in this folder has changed meanwhile, so the tick is gone.',
    confirm: 'I understand that everyone will see what is in it',
    confirmEmpty: 'I understand that everyone will see this folder',
    /** `n` skills that are given out, also those that nobody gets; undefined when that is not known. */
    given: (n: number | undefined) => {
      if (n === undefined) {
        return 'If skills of this folder are given out, those who do not see the folder do not get them.';
      }
      return `${formatCount(n)} ${plural(n, { one: 'skill of this folder is', other: 'skills of this folder are' })} given out. Those who do not see the folder do not get ${plural(n, { one: 'it', other: 'them' })}.`;
    },
    waiting: (n: number | undefined) => {
      if (n === undefined) {
        return 'If a version waits for review here, only an administrator can approve it without a review, and publishing a newer version makes that impossible.';
      }
      return `${formatCount(n)} ${plural(n, { one: 'version waits', other: 'versions wait' })} for review here. Without a review only an administrator can approve ${plural(n, { one: 'it', other: 'them' })}, and publishing a newer version makes that impossible.`;
    },
    /** After that number. */
    waitingArchived: 'Archived items may have waiting versions too.',
    changed: 'Somebody else changed these rules meanwhile. Saving replaces theirs with yours.',
    changedShown: 'Somebody else changed these rules meanwhile. These are the new ones.',
    stale: 'These rules may be out of date: the latest could not be loaded.',
    notSaved: {
      title: 'Not saved',
      rules: 'The rules have just changed. Look at them before you save.',
      /** Not its rules, nor what is in it. */
      folder: 'This folder has just changed. Look at it before you save.',
      contents: 'What is in this folder has just changed. Look at it before you save.',
      unknown: 'The rules there are now could not be loaded.',
    },
    save: 'Save the rules',
    saving: 'Saving…',
    saved: 'Rules saved',
    remove: 'Remove the rules',
    removeTitle: (folder: string) => `Remove the rules of ${folder}?`,
    removeHint:
      'Everyone who can sign in then sees the folder and can publish into it, without a review.',
    removeHintArchived:
      'Everyone who can sign in then sees the folder and, once it is restored, can publish into it, without a review.',
    changedMeanwhile: 'Somebody else changed these rules meanwhile.',
    contentsMeanwhile: 'What is in this folder has changed meanwhile.',
    notRemoved: {
      title: 'Not removed',
      rules: 'The rules have just changed. Read this again before you go on.',
      folder: 'This folder has just changed. Read this again before you go on.',
      contents: 'What is in this folder has just changed. Read this again before you go on.',
      unknown: 'The rules there are now could not be loaded.',
    },
    removed: 'Rules removed',
  },
  /** Who may see a skill or subagent and why (`artifacts/AccessPage.tsx`), and what a move changes. */
  artifactAccess: {
    title: 'Who can see this',
    failed: 'Who can see this could not be loaded',
    stale: 'Who can see this may be out of date',
    /** A denial from an earlier answer. Not for a text that begins with a name: it loses the capital. */
    before: (text: string) => `At the last check: ${text.charAt(0).toLowerCase()}${text.slice(1)}`,
    openRules: 'Rules of the folder',
    /** The rows of the rules, on this page and on the one of the folder. */
    rules: {
      sees: 'Who sees it',
      canSignIn: 'Everyone who can sign in',
      whoSees: 'Everyone who sees it',
      open: 'It is in the list of folders for everyone.',
      closed: 'Nobody else sees the folder or what is in it, except administrators.',
      publishes: { folder: 'Who publishes into it', artifact: 'Who publishes new versions' },
      alsoMove: {
        folder: 'They also move and archive what is in it.',
        artifact: 'They also move and archive it.',
      },
      /** In place of what is done there, while it is archived. */
      archived: {
        publishes: {
          folder: 'Nothing can be published there until the folder is restored.',
          artifact: 'Nothing can be published until it is restored.',
        },
        /** After that. */
        alsoMove: {
          folder: 'Then they also move and archive what is in it.',
          artifact: 'Then they also move and archive it.',
        },
        approves: {
          folder: 'Nothing can be approved there until the folder is restored.',
          artifact: 'Nothing can be approved until it is restored.',
        },
        atOnce: {
          folder: 'Nothing goes live there until the folder is restored.',
          artifact: 'Nothing goes live until it is restored.',
        },
      },
      approves: 'Who approves changes',
      nobody: 'Nobody, they go live at once',
      nobodyBefore: 'At the last check: nobody',
      onlyAdmins: 'Administrators only',
      waits:
        'A new version waits until one of them approves it. Nobody but an administrator approves their own.',
      groupsOf: (names: string[]) => rulesGroups(names.length, names.join(', ')),
      /** `n` groups, of which a long list is cut. */
      groupsAs: rulesGroups,
      peopleOf: (n: number) => `${n} ${plural(n, { one: 'person', other: 'people' })}`,
    },
    fromPolicy: (folder: string) => `These are the rules of the folder ${folder}.`,
    fromDefault: (folder: string) =>
      `The folder ${folder} has no rules of its own, so it is open to everyone.`,
    admins: 'Administrators see and may do everything.',
    folderArchived: 'The folder is archived: agents do not get what is in it.',
    archived: 'It is archived: agents do not get it.',
    unpublished:
      'Nothing is published yet: only its authors, the reviewers and administrators know about it.',
    /** The same notes from an earlier answer. */
    noteBefore: {
      folderArchived:
        'At the last check the folder was archived: agents did not get what was in it.',
      archived: 'At the last check it was archived: agents did not get it.',
      unpublished:
        'At the last check nothing was published: only its authors, the reviewers and administrators knew about it.',
      /** After one of the others. */
      alsoUnpublished:
        'Nothing was published either: only its authors, the reviewers and administrators knew about it.',
    },
    given: {
      title: 'Given out',
      give: 'Give it out',
      change: 'Change',
      everyone: 'Everyone',
      nobody: 'To nobody.',
      addThemselves: 'People who see it can add it themselves.',
      required: 'Those of them who see it get it without asking, and they cannot remove it.',
      default: 'Those of them who see it get it without asking, and they may remove it.',
      /** In place of that while no agent gets it. */
      keptFromAll: {
        folderArchived: 'Nobody gets it now: its folder is archived.',
        archived: 'Nobody gets it now: it is archived.',
        unpublished: 'Nobody gets it yet: nothing is published.',
      },
      /** The same from an earlier answer. */
      keptBefore: {
        folderArchived: 'At the last check nobody got it, because its folder was archived.',
        archived: 'At the last check nobody got it, because it was archived.',
        unpublished: 'At the last check nobody got it, because nothing was published.',
      },
      requiredThen: 'When they get it, they cannot remove it.',
      defaultThen: 'When they get it, they may remove it.',
      failed: 'It cannot be changed here now',
    },
    unreachedEveryone: (folder: string) =>
      `It is given to everyone, but the folder ${folder} is not visible to everyone: those who do not see it will not get the skill.`,
    unreachedGroups: (folder: string, groups: string[]) =>
      `The folder ${folder} is not visible to the ${plural(groups.length, { one: 'group', other: 'groups' })} ${groups.join(', ')}: ${plural(groups.length, { one: 'its', other: 'their' })} members will not get the skill, unless they see the folder for another reason.`,
    unreachedPeople: (folder: string, people: string[]) =>
      `The folder ${folder} is not visible to ${people.join(', ')}: they will not get the skill.`,
    check: 'Check a person',
    checkField: (kind: 'skill' | 'subagent') =>
      `Whether a person or a service account sees this ${kind}, and why`,
    checkPlaceholder: 'Name or email',
    peopleFailed: 'The people to choose from could not be loaded',
    personFailed: (name: string) => `The answer about ${name} could not be loaded`,
    personStale: (name: string) => `The answer about ${name} may be out of date`,
    /** Over an earlier answer. */
    asOf: (date: string) => `At the last check, ${date}:`,
    sees: 'Sees it',
    seesNot: 'Does not see it',
    /** In place of the reasons of the folder, which do not show a draft to anybody. */
    seesDraft: 'Nothing is published yet: they wrote a version of it or may review it.',
    reasons: {
      admin: 'administrator',
      everyone: 'the folder is open to everyone',
      named: 'named in the rules of the folder',
      groups: (names: string[]) =>
        `through the ${plural(names.length, { one: 'group', other: 'groups' })} ${names.join(', ')}`,
    },
    denied: {
      disabled: 'The account is turned off.',
      suspended:
        'The identity provider refused the last sign-in. Their tokens and sessions do not work until they sign in again.',
      // Whom the provider manages: a sign-in helps only if it does not send their groups. The API
      // does not say whether it does, the words hold in both cases.
      suspendedManaged:
        'The identity provider last gave them no access. Their tokens and sessions do not work until the login group is restored there. If the provider does not send groups, they also have to sign in again.',
      folder: (folder: string) => `The folder ${folder} is not open to them.`,
      unpublished:
        'Nothing is published yet: they did not write it, and no version of it waits for their review.',
    },
    gets: 'An administrator gives it to them',
    getsNot: 'Given to them, but they do not get it',
    notGiven: 'No administrator gives it to them',
    givenReasons: {
      everyone: 'to everyone',
      named: 'to them by name',
      admin: 'because they are an administrator',
    },
    cannotRemove: 'They cannot remove it.',
    mayHaveRemoved: 'They may have removed it: that is their own choice and is not shown.',
    canAdd: 'They can still add it themselves.',
    getsNotWhy: {
      notSeen: 'They do not see it.',
      folderArchived: 'Its folder is archived.',
      archived: 'It is archived.',
      unpublished: 'Nothing is published yet.',
    },
    groupsAsOf: (date: string) =>
      `Last successful sign-in: ${date}. A sign-in through your identity provider updates their groups.`,
    neverSignedIn: 'They have never signed in: their groups may change at the first sign-in.',
    managed:
      'Only the groups of the identity provider count for them, not local groups or their name.',
    serviceGroups: 'The groups of a service account are kept here.',
    openPerson: (name: string) => `Open ${name}`,
    move: {
      change: 'What changes',
      now: 'Now',
      after: 'After the move',
      same: 'The same',
      seenBy: 'Seen by',
      seenOncePublished: 'Seen by, once published',
      publishedBy: 'Published by',
      approvedBy: 'Changes approved by',
      /** To who is not told their names. */
      some: 'Some groups and people',
      whoSees: (folder: string) => `Everyone who sees ${folder}`,
      reviewer: 'A reviewer',
      failed: 'What the move changes could not be loaded, so it cannot be moved now',
      stale: 'What the move changes may be out of date, so it cannot be moved now',
      opensTitle: 'Everyone will see it',
      opensTitleDraft: 'Everyone will see it once it is published',
      onlySomeNow: (kind: 'skill' | 'subagent') =>
        `Now only some groups and people see this ${kind}.`,
      opens: (to: string) => `${to} is open to everyone who can sign in.`,
      confirm: (kind: 'skill' | 'subagent') => `I understand that everyone will see this ${kind}`,
      confirmDraft: (kind: 'skill' | 'subagent') =>
        `I understand that everyone will see this ${kind} once it is published`,
      othersLose:
        'Everyone outside these groups and people stops seeing it, except administrators.',
      groupsLose: (groups: string[], to: string) =>
        `${membersOf(groups)} stop seeing it, unless they see ${to} for another reason.`,
      peopleLose: (names: string[], to: string) =>
        `${names.join(', ')} ${plural(names.length, { one: 'stops', other: 'stop' })} seeing it, unless they see ${to} for another reason.`,
      groupsGain: (groups: string[]) =>
        `${membersOf(groups)} start seeing it, if they did not before.`,
      peopleGain: (names: string[]) =>
        `${names.join(', ')} ${plural(names.length, { one: 'starts', other: 'start' })} seeing it, if they did not before.`,
      otherAudience:
        'Both folders are open only to some, not necessarily the same ones. An administrator can tell who sees them.',
      followers: (from: string, to: string) =>
        `Agents of people who follow ${from} stop getting it from there, agents of those who follow ${to} start.`,
      waitingReviewed: (to: string) =>
        `The version that waits for review goes with it, and the reviewers of ${to} decide on it.`,
      waitingNotReviewed:
        'The version that waits for review goes with it, and only an administrator can approve it there.',
      /** To who would not be told of a waiting version. */
      mayWait: 'If a version waits for review, it moves too.',
      notMoved: {
        title: 'Not moved',
        changed: 'What the move changes is not the same any more. Look at it before you go on.',
        /** What the move changes is the same. */
        outdated: 'It or one of the two folders has just changed. Look at this before you go on.',
        unknown: 'What the move changes could not be loaded again.',
        /** Somebody else has moved it there. */
        already: (folder: string) => `It is in ${folder} already.`,
        /** `others`: there are folders left to choose from. */
        gone: (folder: string, others: boolean) =>
          `${folder} is not offered any more.${others ? ' Choose another.' : ''}`,
      },
      copies: {
        skill: 'Copies that people installed stay.',
        subagent: 'Copies already on computers stay.',
      },
    },
  },
  history: {
    empty: 'Nothing has been published yet.',
    current: 'Current',
    restoredFrom: (n: number) => `Restored from version ${n}`,
    /** Before its hash. */
    fromCommit: 'From commit',
    failed: 'The history could not be loaded',
    stale: 'The history may be out of date',
    search: 'Find a version, an author or a message',
    /** Without a search. */
    none: 'No versions to show',
    nothingFoundHint: 'No version matches the search.',
    clearSearch: 'Clear the search',
    noun: (n: number) => plural(n, { one: 'version', other: 'versions' }),
    pickLabel: (n: number) => `Compare version ${n}`,
    compareVersions: 'Compare versions',
    compare: 'Compare',
    tickTwo: 'Tick two versions to compare them',
    tickedOne: (n: number) => `Version ${n} and one more`,
    tickedTwo: (from: number, to: number) => `Versions ${from} and ${to}`,
    clearTicks: 'Clear the ticks',
    whatChanged: 'What changed',
    whatChangedIn: (n: number) => `What changed in version ${n}`,
    open: 'Open',
    openVersion: (n: number) => `Open version ${n}`,
    restore: 'Restore',
    restoreVersion: (n: number) => `Restore version ${n}`,
    restoreTitle: (n: number) => `Restore version ${n}?`,
    /** What follows, a sentence each. */
    becomesNew: 'Its content becomes a new version.',
    servedAtOnce: 'Agents get it at once.',
    publishedAtOnce: 'It is published at once.',
    isReviewed: (folder: string) =>
      `Changes in ${folder} are reviewed, so it waits for a reviewer first.`,
    replaces: (author: string) =>
      `The version that ${author} sent for review is replaced by it and is lost.`,
    replacesYours: 'The version that you sent for review is replaced by it and is lost.',
    /** To who would not be told of a waiting version. */
    mayReplace: 'If another version waits for review, this one replaces it.',
    olderStay: 'Older versions stay as they are.',
    restored: (newNumber: number, from: number) =>
      `Version ${newNumber} created from version ${from}`,
    /** Told after the question has closed, so it names what it is about. */
    notRestored: (n: number, slug: string, why: string) =>
      `Version ${n} of ${slug} was not restored. ${why}`,
    conflict: 'Someone published a newer version meanwhile. Look at the history and try again.',
  },
  /** The comparison of two versions. */
  comparison: {
    historyOf: (name: string) => `History of ${name}`,
    openHistory: 'Open the history',
    badRange: 'Choose two versions to compare',
    published: (from: number, to: number) =>
      `From ${from === 0 ? 'nothing' : `version ${from}`} to version ${to}`,
    first: 'What version 1 brought',
    waiting: 'What the waiting version changes',
    firstWaiting: 'The first version, waiting for review',
    toWaiting: (from: number) =>
      `From ${from === 0 ? 'nothing' : `version ${from}`} to the waiting version`,
    nothingWaits: 'Nothing waits for review now',
    failed: 'The changes could not be loaded',
    stale: 'The changes may be out of date',
    authorFailed: 'Who wrote this version could not be loaded',
  },
  skillSet: {
    /** The page "My skills". */
    page: {
      title: 'My skills',
      description:
        'What your agents get by themselves. They can still find every other skill that is open to you.',
      browse: 'Browse skills',
      failed: 'Your skills could not be loaded',
      stale: 'This page may be out of date',
      choicesFailed:
        'Why your agents get these skills could not be loaded, so nothing can be changed here now',
      search: 'Find one of these skills',
      from: 'Where from',
      fromAnywhere: 'From anywhere',
      fromOptions: {
        required: 'Required',
        given: 'Given by an administrator',
        added: 'Added by you',
        folder: 'From a folder',
      },
      reasons: {
        required: 'Required by an administrator',
        given: 'Given by an administrator',
        added: 'You added it',
      },
      /** Of a skill that would stay without it. */
      alsoAdded: 'You also added it',
      undoAdding: 'Undo adding',
      undoAddingAria: (name: string) => `Undo adding ${name}`,
      empty: 'Your agents get no skills by themselves',
      emptyHint: 'Add the ones they should always have, or follow a folder.',
      folders: 'Folders you follow',
      foldersNone: 'None.',
      foldersHint:
        'Your agents get every skill in them, new ones too. A single skill of a folder cannot be taken out.',
      folderArchived: 'Archived: nothing comes from it now',
      browseFolders: 'Browse folders',
      removed: 'Removed by you',
      removedNone: 'Nothing.',
      removedHint: 'An administrator gave them to you, and you took them out.',
      addAgain: 'Add again',
      addAgainAria: (name: string) => `Add again ${name}`,
    },
    follow: {
      follow: 'Follow',
      followAria: (name: string) => `Follow ${name}`,
      unfollow: 'Unfollow',
      unfollowAria: (name: string) => `Unfollow ${name}`,
      following: 'Following',
      followed: (name: string) => `You follow ${name}: your agents get its skills`,
      unfollowed: (name: string) => `You no longer follow ${name}`,
    },
    mine: {
      added: 'Added: your agents get this skill',
      addedNotServed: 'Added, but your agents do not get it now: it is archived or not published.',
      archived: 'Your agents do not get it now: it is archived.',
      removed: 'Removed: your agents no longer get it by themselves',
      /** The last change that was made, when something after it failed. */
      made: {
        subscribed: 'The skill is added.',
        unsubscribed: 'The skill is no longer added by you.',
        hidden: 'Your removal is saved.',
        shown: 'Your removal is taken back.',
      },
      unchecked: (error: string) => `What your agents get now could not be checked: ${error}`,
      restFailed: (error: string) => `The rest was not done: ${error}`,
      /** Why the skill is still in the set, by its strongest reason. */
      stays: {
        required: 'Your agents still get it: an administrator requires it.',
        folder: 'Your agents still get it: it is in a folder you follow.',
        added: 'Your agents still get it: you added it.',
        given: 'Your agents still get it: an administrator gives it to you.',
      },
    },
  },
  /** What administrators give out; the API calls it a baseline. */
  teamSkills: {
    title: 'Team skills',
    description:
      "Skills that people's agents get without asking. Everything else people add themselves in Library.",
    give: 'Give out a skill',
    columns: {
      skill: 'Skill',
      folder: 'Folder',
      who: 'Who gets it',
      people: 'People',
      actions: 'Actions',
    },
    /** In front of the value on a phone. */
    whoShort: 'Gets it',
    everyoneAlone: 'Everyone',
    /** In the middle of a sentence. */
    everyone: 'everyone',
    /** A skill that is given out and reaches nobody. */
    nobody: {
      archived: {
        state: 'Nobody now',
        why: (who: string) => `The skill is archived. It was for ${who}.`,
      },
      unpublished: {
        state: 'Nobody yet',
        why: (who: string) => `It is not published yet. It is for ${who}.`,
      },
    },
    removal: { may: 'May remove it', cannot: 'Cannot remove it' },
    search: 'Find a skill',
    anyFolder: 'All folders',
    anyWho: 'Given to anyone',
    anyRemoval: 'Can or cannot remove',
    noun: (n: number) => plural(n, { one: 'skill', other: 'skills' }),
    failed: 'The list could not be loaded',
    stale: 'This list may be out of date',
    reachFailed: 'Which of these skills are archived or not published could not be checked',
    empty: 'No skill is given out yet',
    emptyHint: 'Give one to everyone or to a group, and their agents get it at once.',
    change: 'Change',
    changeAria: (skill: string) => `Change who gets ${skill}`,
    stop: 'Stop giving',
    stopAria: (skill: string) => `Stop giving ${skill}`,
    stopTitle: (skill: string) => `Stop giving ${skill}?`,
    stopDescription:
      'It stays in Library. People who did not add it themselves and do not follow its folder stop getting it.',
    stopped: 'No longer given out',
    /** Gives out a skill, or changes who gets it. */
    sheet: {
      title: 'Give out a skill',
      titleOf: (skill: string) => `Who gets ${skill}`,
      skill: 'Skill',
      skillPlaceholder: 'Choose a skill',
      skillNone: 'No skills found',
      skillRequired: 'Choose a skill',
      whoRequired: 'Choose at least one group or person',
      /** After the name, in the list to choose from. */
      givenMark: 'given out already',
      given: 'This skill is given out already. You are changing who gets it.',
      maybeGiven:
        'It is not known now whether this skill is given out already. If it is, this replaces who gets it.',
      /** Given out by somebody else while the settings were entered here. */
      givenMeanwhile:
        'This skill is given out already. Save replaces who gets it with what is here.',
      changed:
        'Somebody else has changed who gets this skill. Save replaces that with what is here.',
      notGiven: 'This skill is no longer given out. Give out starts it again.',
      maybeStale: 'The latest list could not be loaded: these settings may be out of date.',
      who: 'Who gets it',
      remove: 'Can they remove it?',
      may: 'Yes, for themselves',
      cannot: 'No, it is required',
      give: 'Give out',
      save: 'Save',
      saving: 'Saving…',
      saved: 'Saved',
    },
  },
  skillFiles: {
    files: 'Files',
    count: (n: number) => `${n} ${plural(n, { one: 'file', other: 'files' })}`,
    copy: 'Copy the text',
    source: 'The text of the file',
    failed: 'The file could not be loaded',
    binary: 'This file is binary and cannot be shown.',
    download: 'Download',
    empty: 'This file is empty.',
    noFile: 'This version has no such file.',
  },
  subagent: {
    settings: 'What it runs with',
    model: 'Model',
    models: { inherit: 'Same as the main agent', sonnet: 'Sonnet', opus: 'Opus', haiku: 'Haiku' },
    tools: 'Tools',
    allTools: 'All tools',
    noTools: 'No tools',
    skills: 'Skills it loads',
    noSkills: 'No skills',
  },
  access: {
    notFound: 'Page not found',
    forbidden: 'Access denied',
    forbiddenHint: 'This section is for administrators only.',
  },
  confirm: {
    cancel: 'Cancel',
  },
  copy: {
    copy: 'Copy',
    copied: 'Copied',
    failed: 'Could not copy: the text is selected, press Ctrl+C (⌘C).',
  },
  errors: {
    title: 'Error',
    unknown: 'Something went wrong',
    network: 'Cannot reach the server. Check your connection and try again.',
    badResponse: 'The server returned an unexpected response. Try again.',
    http: (status: number) => `Server error (${status}). Try again.`,
    /** Texts for server error codes that mean something to the person (fixed map). */
    codes: {
      server_conflict: 'This server was changed by someone else. Reload the page.',
      // The sub of the name is taken: by a service account, or by a person.
      service_account_exists: 'This name is already in use. Choose another.',
      group_exists: 'A group with this name already exists.',
      directory_managed: 'Managed by the identity provider: change it there.',
    } as Record<string, string>,
  },
  login: {
    title: 'Sign in to MCP Registry',
    hint: 'Your organization signs you in, and you come back here.',
    submit: 'Sign in with SSO',
    sessionEnded: {
      sso: 'Your session ended. Sign in again to go on from this page.',
      // A link leads to Home.
      link: 'Your session ended. Sign in again.',
      nobody: 'Your session ended.',
    },
    localHint:
      'Single sign-on is not set up here. You sign in with a one-time link. Whoever runs this gateway makes it on the server with this command:',
    localCommandLabel: 'the command that makes a sign-in link',
    localCommand: 'mcp-registry login-link <sub>',
    localSub: '<sub>',
    localNote: 'is the ID of the person. Open the link in this browser. It works once.',
    nobodyTitle: 'Nobody can sign in now.',
    nobodyHint:
      'Single sign-on is not set up, and sign-in links are turned off. Whoever runs this gateway can change that.',
    linkTitle: 'Sign in with a one-time link?',
    linkHint:
      'It signs you in as the person it was made for. Continue only if you asked for it or your administrator gave it to you.',
    /** The name of the person follows. */
    linkSignedInAs: 'You are signed in as',
    linkForOther: 'The link may be for someone else.',
    linkSessionUnknown:
      'The gateway could not check whether you are signed in now. The link may be for someone else.',
    linkCancel: 'Cancel',
    switchConfirm: 'Sign in with the link',
    switchCancel: 'Stay signed in',
    linkSending: 'Signing in…',
    /** `name` is null when the gateway did not say who is signed in. */
    linkRejected: (name: string | null) =>
      name === null
        ? 'The link did not work. The gateway could not check whether you are signed in now.'
        : `The link did not work. You are signed in as ${name}.`,
    linkUnanswered: (name: string | null) =>
      name === null
        ? 'The gateway did not answer about the link. It could not check whether you are signed in now.'
        : `The gateway did not answer about the link. You are signed in as ${name}.`,
    linksDisabledTitle: 'Sign-in links are turned off',
    linksDisabled: 'This gateway does not accept one-time links. Nothing was sent.',
    linksDisabledBack: 'Back to sign-in',
    linksDisabledHome: 'Go to Home',
    errorTitle: 'You could not sign in',
    errors: {
      invalid_state: 'The sign-in took too long or was interrupted. Try again.',
      not_allowed:
        'Your account is not in a group that may sign in. Ask your administrator for access.',
      disabled: 'An administrator turned off your account.',
      // POST /api/auth/link answers forbidden when the identity provider (SCIM) suspended the person.
      forbidden:
        'Your identity provider suspended your access. Ask your administrator to restore your groups there.',
      idp_unavailable: 'The sign-in provider does not answer. Try again later.',
      invalid_link: 'This link is not valid, has expired or was already used. Ask for a new one.',
      // Of the page itself: the answer about a link was lost.
      no_answer:
        'The gateway did not answer. The link may have been used: open it again or ask for a new one.',
      rate_limited: 'Too many failed attempts. Wait a minute and try again.',
      oidc_not_configured: 'Single sign-on is not set up on this gateway.',
      // POST /api/auth/link answers not_found only when LOGIN_LINKS=off.
      not_found: 'Sign-in links are turned off on this gateway.',
      internal: 'The gateway failed to sign you in. Try again later.',
      unknown: 'The sign-in failed. Try again.',
    } as Record<string, string>,
  },
  tokens: {
    title: 'My agents',
    create: 'Create token',
    createTitle: 'New token',
    name: 'Name',
    namePlaceholder: 'For example, laptop',
    nameHint: 'So that you recognize it later: where it is used.',
    nameRequired: 'Enter a name',
    days: 'Works for, days',
    daysHint: 'Leave empty for the longest time this gateway allows.',
    daysInvalid: 'Enter a whole number of days, 1 or more',
    submit: 'Create',
    submitting: 'Creating…',
    createFailed: 'The token could not be created',
    /** The answer was lost, to the creation or to the renewal. */
    unanswered: 'The gateway did not answer',
    maybeCreated: 'A token may have been created: check the list.',
    token: 'Token',
    connectCommand: 'Connect command',
    shownOnce: 'The token is shown only once',
    shownOnceHint: 'Copy it now. Later you see only how it starts.',
    whereUsed: 'Where will you use it?',
    done: 'Done',
    columns: {
      name: 'Name',
      state: 'State',
      lastUsed: 'Last used',
      expires: 'Expires',
      actions: 'Actions',
    },
    created: 'created',
    active: 'Active',
    expired: 'Expired',
    expiresSoon: 'Expires soon',
    expiresOn: (name: string, date: string) => `Token “${name}” expires on ${date}`,
    renewIt: 'Renew it and give the new one to the agent before then.',
    expireSoon: (n: number) => `${n} tokens expire within 14 days`,
    renewThem: 'Renew them and give the new ones to the agents before they stop working.',
    revoked: 'Revoked',
    revoke: 'Revoke',
    revokeAria: (name: string) => `Revoke token ${name}`,
    revokeTitle: 'Revoke token?',
    revokeDescription: (name: string) => `Token "${name}" will stop working immediately.`,
    revokeExpired: (name: string) =>
      `Token "${name}" has expired already and will be marked as revoked.`,
    revokedToast: 'Token revoked',
    showOld: (n: number) => `Show ${n} old ${plural(n, { one: 'token', other: 'tokens' })}`,
    hideOld: 'Hide old tokens',
    /** The command and the API say "rotate", the pages "renew". */
    rotate: 'Renew',
    rotateAria: (name: string) => `Renew token ${name}`,
    rotateTitle: (name: string) => `Renew token “${name}”?`,
    /** `replaced` tokens of this name work now; undefined when that is not known. */
    rotateDescription: (name: string, replaced = 1) =>
      `You get a new token with this name. It replaces every token named “${name}” that still works${
        replaced > 1 ? `, ${replaced} now` : ''
      }. Give it to your agents before the old ${replaced > 1 ? 'ones stop' : 'one stops'}.`,
    graceHours: 'The old token keeps working for, hours',
    graceHoursHint: 'From 0 (it stops now) to 720, and never past its own last day.',
    graceHoursInvalid: 'Enter a whole number of hours from 0 to 720',
    rotateSubmit: 'Renew',
    rotating: 'Renewing…',
    rotateFailed: 'The token could not be renewed',
    rotatedTitle: (name: string) => `New token “${name}”`,
    signOutEverywhere: 'Sign out everywhere',
    signOutEverywhereHint: 'Ends all your sessions in browsers, this one too. Agents keep working.',
    signOutEverywhereTitle: 'Sign out in every browser?',
    signOutEverywhereDescription:
      'Every web session of yours ends now, this one too. Your agents keep working.',
    /** The person's own, on My agents. */
    own: {
      hint: 'Programs that use the gateway under your name. Revoke one, and it stops at once.',
      tokens: 'Tokens',
      create: 'Create a token',
      /** `cli` stands between the two. */
      tokensFor: 'For agents without a browser, scripts and the',
      cli: 'skills-registry',
      tokensAct: 'command. Whoever has a token acts under your name.',
      none: 'No tokens yet.',
      noneWorks: 'No tokens that work.',
      earlierNone: 'None that work in the earlier list.',
      failed: 'Your tokens could not be loaded',
      stale: 'Your tokens may be out of date',
      revokeQuestion: (name: string, works: boolean) => ({
        title: `Revoke token “${name}”?`,
        description: works
          ? 'An agent that uses it stops working at once.'
          : 'It has expired already and will be marked as revoked.',
      }),
    },
  },
  /** The first page: what waits for the person, what their agents did, their agents and skills. */
  home: {
    title: 'Home',
    headings: {
      addServer: 'Add a server',
      addServerHint: 'No services are open to you. Add an MCP server and choose who may use it.',
      noServices: 'No services yet',
      noServicesHint:
        'Your administrator has not opened any to you. They appear here as soon as that happens.',
      noAgent: 'No agent connected',
      /** What a new agent could use: every service, some of them, none yet; or that is not known. */
      noAgentHint: {
        all: 'Connect one, and it can use the services that are open to you.',
        some: 'Connect one, and it can use the services that are ready. The rest needs your sign-in.',
        none: 'Connect one, then sign in to the services it should use.',
        unknown: 'Connect one, and it acts under your name.',
      },
      needs: (n: number) => `${n} ${plural(n, { one: 'thing needs', other: 'things need' })} you`,
      /** Beside a sign-in that has expired. */
      restWorks: 'The other services you use and your agents work.',
      allWorks: 'The services you use and your agents work.',
      /** Beside the problems of the gateway. */
      nothingElse: 'Nothing else waits for you.',
      nothingToUse: 'Until you sign in to a service, your agents have none to use.',
      calm: 'Everything works',
      calmHint: 'Every service you use is ready, and nothing waits for you.',
      /** The guide was left, and there was no call yet. */
      noAgentYet: 'No agent connected yet',
      noCallsYet: (agents: number) =>
        agents === 1
          ? 'Your agent has not called anything yet'
          : 'Your agents have not called anything yet',
      guideLeft: 'You left the guide. You can go on with it at any time.',
      goOn: 'Go on with the guide',
      notConnected: 'No service connected',
      notConnectedHint: 'Sign in to one, and your agents can use it.',
    },
    needs: {
      title: 'Needs you',
      gatewayHint: (n: number) =>
        `${n === 1 ? 'It affects' : 'They affect'} other people too. Only administrators see this line.`,
      openOverview: 'Open Overview',
      gatewayComing: 'Still looking for problems in the gateway…',
      gatewayFailed: 'Problems of the gateway could not be checked',
      signInHint: 'Your sign-in expired. Your agents cannot use it until then.',
      /** `days` are whole days, so 0 is less than one. */
      token: (name: string, days: number) => `Token “${name}” expires ${inDays(days)}`,
      tokenHint: (date: string) => `The agent that uses it stops working on ${date}.`,
      unusedTokenHint: (date: string) => `Nobody has used it yet. It stops working on ${date}.`,
      renew: 'Renew',
      renewAria: (name: string) => `Renew token ${name}`,
      allTokens: 'All tokens',
      review: 'Review',
      reviewOf: (name: string) => `Review ${name}`,
      reviewHint: (author: string, date: string) => `${author}, ${date}`,
      allReviews: 'All reviews',
      servicesComing: 'Still loading your services…',
      servicesFailed: 'Your services could not be loaded',
      servicesStale: 'Your services may be out of date',
      reviewsComing: 'Still loading your reviews…',
      reviewsFailed: 'Your reviews could not be loaded',
      reviewsStale: 'Your reviews may be out of date',
    },
    week: {
      byAgents: (n: number) => `${plural(n, { one: 'call', other: 'calls' })} by your agents`,
      signInExpired: (n: number, failed: number, name: string) =>
        `${because(n, failed)} your sign-in to ${name} expired.`,
      signInMissing: (n: number, failed: number, name: string) =>
        `${because(n, failed)} you are not signed in to ${name}.`,
      timeout: (n: number, failed: number) =>
        `${because(n, failed)} a service did not answer in time.`,
      mostUsed: 'Most used',
      mostUsedUnknown: 'Not available while your services cannot be loaded.',
      usedAria: (name: string, calls: number) =>
        `${name}, ${formatCount(calls)} ${plural(calls, { one: 'call', other: 'calls' })}`,
      others: 'Others',
      empty: 'No calls in the last 7 days',
      emptyHint: 'What your agents do in your services shows up here.',
      failed: 'Your calls could not be loaded',
      stale: 'Your calls may be out of date',
    },
    unconnected: {
      one: (name: string) => `${name} is open to you but not connected.`,
      /** Of two or more. */
      many: (names: string[]) =>
        `${names.length} services are open to you but not connected: ${several(names)}.`,
      see: 'See services',
    },
    agents: {
      title: 'Your agents',
      browser: (date: string) => `Browser sign-in, used ${date}`,
      used: (date: string) => `Used ${date}`,
      neverUsed: 'Not used yet',
      all: (n: number) => `All ${n} agents`,
      allUncounted: 'All agents',
      empty: 'No agents connected',
      emptyHint: 'The programs you connect show up here.',
      coming: 'Still loading your agents…',
      programsFailed: 'The agents you signed in through the browser could not be loaded',
      programsStale: 'The agents you signed in through the browser may be out of date',
      tokensFailed: 'Your tokens could not be loaded',
      tokensStale: 'Your tokens may be out of date',
    },
    skills: {
      title: 'Skills your agents get',
      mine: 'My skills',
      all: (n: number) => `All ${n} skills`,
      required: 'Required',
      empty: 'No skills yet',
      emptyHint: 'Add skills in the library, and your agents get them.',
      failed: 'Your skills could not be loaded',
      stale: 'Your skills may be out of date',
    },
    /** For a person whose agents have never made a call. `names` of agents are as `agentName` puts them. */
    guide: {
      title: 'Getting started',
      welcome: (name: string) => (name === '' ? 'Welcome' : `Welcome, ${name}`),
      hint: 'Three steps, and your agent can work with your team’s services.',
      skip: 'Skip the guide',
      done: 'Done',
      skipped: 'Skipped',
      next: 'Next',
      agentName: { browser: (name: string) => name, token: (name: string) => `“${name}”` },
      nowOpen: (step: string) => `Next step: ${step}.`,
      pressNext: 'Choose Next to go on.',
      pressFinish: 'Choose Finish to end the guide.',
      finishLater: 'You can finish the guide in step 3.',
      stopped: (minutes: number) =>
        `This page stopped looking after ${minutes} minutes in which nobody used it.`,
      checkNow: 'Check now',
      tokenComing: 'Your token is being created in step 1.',
      tokenFailed: 'Your token could not be created. Open step 1 to try again.',
      tokenUnsure:
        'The gateway did not answer. Your token may have been created. Open step 1 to go on.',
      tokenKept:
        'Your new token is in step 1, and it is shown only once. You can skip the guide or sign in to a service after you choose Done or Next there.',
      agent: {
        maybeCreated: 'A token may have been created: look in My agents.',
        title: 'Connect your agent',
        summary: 'Claude Code, Codex, OpenCode, Cursor or another program that speaks MCP',
        notices: 'This page notices your agent by itself.',
        waiting: 'Waiting for your agent. This page goes on by itself.',
        /** With a new token on the page, which stays until the person dismisses it. */
        waitingOnly: 'Waiting for your agent.',
        waitingFor: (names: string[]) => `Waiting for ${several(names)}`,
        notAnswering: 'The last check did not work. This page keeps trying.',
        connected: (names: string[]) =>
          `${several(names)} ${names.length === 1 ? 'is' : 'are'} connected`,
        another: 'Connect another agent',
        otherWay: 'Connect in another way',
      },
      services: {
        title: 'Sign in to your services',
        summary: 'Agents act under your name',
        hint: 'Your agents act in these services under your name, so each asks you to sign in once. Take the ones you use, the others can wait.',
        nothing: 'None of your services asks you to sign in now.',
        noServices: 'No services are open to you now.',
        connected: (names: string[]) => `${several(names)} connected`,
        freeCount: (n: number) =>
          `${n} ${plural(n, { one: 'service already works', other: 'services already work' })} without a sign-in`,
        free: (names: string[]) =>
          `${several(names)} already ${names.length === 1 ? 'works' : 'work'} without a sign-in.`,
        alsoConnected: (names: string[]) =>
          `${several(names)} ${names.length === 1 ? 'is' : 'are'} connected too.`,
        more: (n: number) =>
          `${n} more ${plural(n, { one: 'service asks', other: 'services ask' })} for your sign-in.`,
        skip: 'Skip for now',
      },
      questions: {
        title: 'Ask your agent something',
        summary: 'See it work',
        hint: (n: number) =>
          n === 1 ? 'Paste this to your agent:' : 'Paste one of these to your agent:',
        /** By the usual short name of a service. */
        known: {
          gitlab: 'Which merge requests wait for my review?',
          github: 'Which pull requests wait for my review?',
          jira: 'What is assigned to me in Jira?',
          confluence: 'Find the page about our release process.',
          sentry: 'Which new errors appeared today?',
          grafana: 'Which alerts are firing now?',
          clickhouse: 'Which tables are in the warehouse?',
        } as Partial<Record<string, string>>,
        /** Makes the agent call a tool: to list the tools is not a call. */
        general: (service: string) =>
          `Call one of the ${service} tools that only read data, and tell me what it returned.`,
        /** For a service of which no tool says that it only reads. */
        careful: (service: string) =>
          `Call one of the ${service} tools and tell me what it returned. Ask me first if it would change anything.`,
        notices: 'This page shows when the first call arrives.',
        waiting: 'Waiting for the first call of your agent.',
        agentFirst: 'Step 1 comes first: connect your agent there.',
        noServices:
          'None of your services is ready for a question. Sign in to one in step 2 first.',
        nothingToAsk: 'None of your services has a tool your agent could call now.',
        called: 'Your agent has made its first call.',
        tokenGoes:
          'Your new token is still in step 1. When you choose Finish, it is gone for good: copy what you need first.',
        finish: 'Finish',
      },
      end: {
        works: 'Your agent works',
        connected: 'Your agent is connected',
        yourAgent: 'Your agent',
        firstCall: (agent: string, service: string | undefined) =>
          `${agent} has made its first call through the gateway${service === undefined ? '' : `, to ${service}`}.`,
        failed: (calls: number, why: string | undefined) =>
          `${calls === 1 ? 'The call did not work' : 'None of its calls has worked so far'}${why === undefined ? '' : `: ${why}`}.`,
        why: {
          expired: (service: string) => `your sign-in to ${service} expired`,
          missing: (service: string) => `you are not signed in to ${service}`,
          timeout: 'the service did not answer in time',
        },
        next: 'What you can do next',
        signInHint: 'Then ask your agent again.',
        services: 'Connect more services',
        servicesHint: (names: string[]) =>
          `${several(names)} ${names.length === 1 ? 'is' : 'are'} waiting for your sign-in.`,
        openTools: 'Open tools',
        skills: 'Give your agents skills',
        skillsHint: 'Short instructions on how your team works.',
        openLibrary: 'Open the library',
        agent: 'Connect one more agent',
        agentHint: 'For example, the editor on your other computer.',
        home: 'Go to Home',
      },
    },
  },
  /** The start of Manage. */
  overview: {
    title: 'Overview',
    headings: {
      problems: (n: number) =>
        `${formatCount(n)} ${plural(n, { one: 'problem', other: 'problems' })} in the gateway`,
      problemsHint: 'No other problems found.',
      calm: 'No problems in the gateway',
      /** `off` servers are turned off. Without `people` it is not known who there is. */
      calmHint: (servers: number, off: number, people?: { people: number; accounts: number }) => {
        const parts = [
          `${servers} ${plural(servers, { one: 'server', other: 'servers' })}${off > 0 ? ' turned on' : ''}`,
        ];
        if (people && people.people > 0) {
          parts.push(
            `${formatCount(people.people)} ${plural(people.people, { one: 'person', other: 'people' })}`,
          );
        }
        if (people && people.accounts > 0) {
          parts.push(
            `${people.accounts} service ${plural(people.accounts, { one: 'account', other: 'accounts' })}`,
          );
        }
        return `${listed(parts)}.`;
      },
      noServers: 'Add the first server',
      noServersHint: 'The gateway comes empty. Add an MCP server and choose who may use it.',
      allOff: 'No server is turned on',
      allOffHint: 'Agents have no tools to call until you turn one on.',
    },
    problems: {
      title: 'Problems',
      needsKey: (server: string) => `${server}: the key is missing`,
      needsKeyHint: 'Agents cannot use this server until you enter the key in its settings.',
      cannotUpdate: (server: string) => `${server}: the tools could not be updated`,
      noAdministrator:
        "The update has no administrator's sign-in to use. Sign in to the server, then press “Update tools” on its page.",
      keepsTools: 'Agents keep the tools of the last successful update.',
      hasNoTools: 'Agents see no tools of it.',
      neverUpdated: (server: string) => `${server}: the tools have not been loaded yet`,
      neverUpdatedHint: 'Agents see no tools of it until the first update.',
      calls: (server: string, failed: number, calls: number) =>
        `${server}: ${formatCount(failed)} of ${formatCount(calls)} calls did not work in the last 24 hours`,
      /** By the most frequent outcome. */
      reasons: {
        transport_error: 'Most often there was no answer from the server.',
        timeout: 'Most often the server did not answer in time.',
        upstream_error: 'Most often the server answered with an error.',
      } as Partial<Record<string, string>>,
      /** `days` are whole days, so 0 is less than one. */
      tokenExpires: (token: string, account: string, days: number) =>
        `Token “${token}” of ${account} expires ${inDays(days)}`,
      tokenExpiresHint: (date: string) => `What uses it stops working on ${date}.`,
      unusedTokenHint: (date: string) => `Nobody has used it yet. It stops working on ${date}.`,
      tokenExpired: (token: string, account: string) =>
        `Token “${token}” of ${account} has expired`,
      tokenExpiredHint: (date: string) =>
        `It stopped working on ${date}, and there is no new token of this name.`,
      openServer: 'Open server',
      seeCalls: 'See calls',
      openAccount: 'Open account',
      /** The name of a link says which one it is about. */
      openServerAria: (server: string) => `Open server ${server}`,
      seeCallsAria: (server: string) => `See calls of ${server}`,
      openAccountAria: (account: string) => `Open account ${account}`,
      showAll: (n: number) => `Show all ${n}`,
      coming: 'Still looking for problems…',
      serversFailed: 'The servers could not be loaded',
      serversStale: 'The servers may be out of date',
      failingFailed: 'The servers whose calls fail could not be loaded',
      failingStale: 'The servers whose calls fail may be out of date',
      tokensFailed: 'The tokens that expire soon could not be loaded',
      tokensStale: 'The tokens that expire soon may be out of date',
    },
    week: {
      ofPeople: (n: number) =>
        `of ${formatCount(n)} ${plural(n, { one: 'person', other: 'people' })} used an agent`,
      why: 'Why calls did not work',
      whyAria: (reason: string, calls: number) =>
        `${reason}, ${formatCount(calls)} ${plural(calls, { one: 'call', other: 'calls' })}`,
      otherReasons: 'Other reasons',
      allWorked: 'Every call worked.',
      empty: 'No calls in the last 7 days',
      emptyHint: 'They appear here when somebody’s agent uses a tool.',
      failed: 'The calls of the last 7 days could not be loaded',
      stale: 'The calls of the last 7 days may be out of date',
    },
    ranking: {
      servers: 'Most used servers',
      allServers: (n: number) => `All ${n} servers`,
      allServersUncounted: 'All servers',
      serversUnknown: 'Not available while the servers cannot be loaded.',
      noServer: 'None of the calls named a server.',
      callers: 'Who calls the most',
      allCalls: 'All calls',
      serviceAccount: 'service account',
      didNotWork,
      row: (name: string, calls: number, note: string | undefined) =>
        `${name}, ${formatCount(calls)} ${plural(calls, { one: 'call', other: 'calls' })}${note === undefined ? '' : `, ${note}`}`,
      /** Not in the list, which may be out of date or older than the calls. */
      unknown: 'Name not known',
    },
    removedPerson: 'Someone who was removed',
    usersFailed: 'People and service accounts could not be loaded',
    usersStale: 'People and service accounts may be out of date',
    changes: {
      title: 'Last changes',
      all: 'All changes',
      by: (who: string) => `${who}, `,
      empty: 'No changes yet',
      emptyHint: 'What is changed in the gateway shows up here.',
      failed: 'The last changes could not be loaded',
      stale: 'The last changes may be out of date',
    },
  },
  agentChoice: {
    label: 'Agent',
    agents: {
      claude: 'Claude Code',
      codex: 'Codex',
      opencode: 'OpenCode',
      cursor: 'Cursor',
      other: 'Another agent',
    },
  },
  connectAgent: {
    title: 'Connect an agent',
    hint: 'Through this gateway your agent can use the services that are open to you.',
    steps: 'How to connect',
    useToken: 'My agent has no browser, use a token',
    useBrowser: 'Sign in through the browser instead',
    commandBrowser: {
      claude:
        'Run this command in a terminal. Then type /mcp in Claude Code, pick mcp-registry and choose Authenticate.',
      codex:
        'Run this command in a terminal. It opens your browser for the sign-in. If no browser opens, use the address it prints. To sign in later, run codex mcp login mcp-registry.',
      // OpenCode 1.x adds it for every project, 2.x for the one the command runs in.
      opencode:
        'Run both commands in a terminal, in the folder of your project. The second one opens your browser for the sign-in. Depending on its version, OpenCode adds the gateway to this project only or to all of them.',
    },
    commandToken: {
      claude: 'Run this command in a terminal. Claude Code then signs in with the token.',
      codex:
        'Run both commands in a terminal. Codex reads the variable at every start, so keep it, for example in your shell profile.',
      opencode:
        'Run this command in a terminal, in the folder of your project. Depending on its version, OpenCode adds the gateway to this project only or to all of them. The token is then in its settings file: do not commit or share it.',
    },
    signInCommand: 'Sign-in command',
    variable: 'Command that sets the token',
    addressBrowser: (agent: string) =>
      `Add an MCP server with this address in the settings of ${agent}. If it supports sign-in to MCP servers, it opens your browser. If not, use a token.`,
    addressToken: (agent: string) =>
      `Add an MCP server with this address and this header in the settings of ${agent}.`,
    /** How the sentences above name the agent. */
    settingsOf: { cursor: 'Cursor', other: 'your agent' },
    tokenHint: 'The agent signs in with a token. Create one for it here.',
    address: 'Address',
    header: 'Header',
  },
  oauth: {
    consentTitle: (agent: string) => `${agent} wants to connect`,
    gets: 'It will use the tools open to you, under your name, until you revoke it in My agents or the gateway ends its access.',
    you: 'You are',
    youUnknown: 'Could not check who is signed in',
    site: 'Site',
    noSite: 'None given',
    describedAt: 'Described at',
    returnsTo: 'Returns to',
    /** Before the host of the page that describes the agent. */
    nameFrom: 'The name comes from a page on',
    unverifiedTitle: 'Nobody checked this name',
    unverified:
      'Nobody confirmed the name or the site. Allow it only if you started this connection just now.',
    unverifiedNoSite:
      'Nobody confirmed the name. Allow it only if you started this connection just now.',
    loopbackTitle: 'Did you start this yourself?',
    /** Before the host of the page that describes the agent; `loopbackAdvice` follows it. */
    loopback: 'The sign-in returns to an app on your computer, not to',
    loopbackAdvice: 'Allow it only if you started it just now, from an app you trust.',
    allow: 'Allow',
    allowing: 'Allowing…',
    deny: 'Deny',
    denying: 'Denying…',
    unsentTitle: 'Your answer did not go through',
    /** No answer came back at least once: the gateway may have taken the decision. */
    unsureTitle: 'Your answer may not have gone through',
    unsent: 'Try again. If it fails again, start the connection again in your agent.',
    notSentTitle: 'Your answer was not sent',
    notSent: 'The gateway could not check who is signed in. Try again.',
    changedTitle: 'The account changed',
    changed: 'Somebody else is signed in now. Check who you are above, then choose again.',
    /** The gateway gives one answer for a request that expired and one that was decided. */
    closedTitle: 'This request is no longer open',
    closed:
      'It may have expired or been answered already. If the agent is not connected, start the connection again in your agent.',
    forbiddenTitle: 'You cannot connect agents',
    forbidden: 'Your account is not allowed to. Nothing was connected.',
    forbiddenUnsure: 'Your account is not allowed to. Your earlier answer may have gone through.',
    notLoaded: 'The request could not be loaded. Try again.',
    errorTitle: 'The agent could not connect',
    openGateway: 'Open the gateway',
    errors: {
      invalid_request: 'The request from the agent is malformed. Connect it again from the agent.',
      invalid_client:
        'This agent is not registered here, or its description could not be read. Connect it again from the agent.',
      invalid_redirect_uri:
        'The agent asked to return to an address it did not register. Connect it again from the agent.',
      server_error: 'The gateway could not process the request. Try again in a moment.',
      unknown: 'The connection did not complete. Connect again from the agent.',
    },
    /** Those let in, on My agents. */
    agents: {
      title: 'Signed in through the browser',
      hint: 'Agents you allowed on the page that opens in your browser. They have no token to copy.',
      none: 'None. Choose “Connect an agent” to add one.',
      earlierNone: 'None in the earlier list.',
      failed: 'These agents could not be loaded',
      stale: 'These agents may be out of date',
      name: 'Name',
      connected: 'Connected',
      lastUsed: 'Last used',
      actions: 'Actions',
      revoke: 'Revoke',
      revokeAria: (name: string) => `Revoke ${name}`,
      revokeTitle: (name: string) => `Revoke ${name}?`,
      revokeDescription: 'It stops working at once. To use it again, connect it again.',
      revokedToast: (name: string) => `${name} revoked`,
    },
  },
  connections: {
    status: { ready: 'Connected', expired: 'Expired', missing: 'Not connected' },
    connect: 'Connect',
    reconnect: 'Reconnect',
    connectAria: (name: string) => `Connect ${name}`,
    reconnectAria: (name: string) => `Reconnect ${name}`,
    disconnect: 'Disconnect',
    disconnectAria: (name: string) => `Disconnect ${name}`,
    disconnectTitle: (name: string) => `Disconnect ${name}?`,
    disconnectDescription: 'Saved credentials will be deleted.',
    disconnected: (name: string) => `${name} disconnected`,
    connected: (name: string) => `${name} connected`,
    tokenFor: (name: string) => `Token for ${name}`,
    saveToken: (name: string) => `Save token for ${name}`,
    tokenSaved: (name: string) => `Token for ${name} saved`,
    tokenPlaceholder: 'Personal access token',
    tokenHint: 'It is not shown again after saving.',
    errorTitle: 'Connection failed',
    errors: {
      unauthenticated: 'Your session expired. Sign in again and retry the connection.',
      denied: 'You declined the connection or the provider did not return an access code.',
      invalid_state: 'The connection attempt expired. Start the connection again.',
      not_found: 'Server not found or not available to you.',
      invalid_auth_kind: 'This server does not use an OAuth connection.',
      exchange_failed:
        'The provider refused the connection. Try again. If it fails again, an administrator should check the client ID and the client secret of this server.',
      internal: 'Internal gateway error. Try again later.',
    },
    /** The dialog in which a person signs in to a service. */
    dialog: {
      signInTitle: (name: string) => `Sign in to ${name}`,
      signInAgainTitle: (name: string) => `Sign in to ${name} again`,
      signInHint: (name: string) =>
        `${name} opens in this tab and asks you to confirm. After that you come back here.`,
      signInKept: 'The gateway keeps the sign-in encrypted. Your agents never see it.',
      signIn: (name: string) => `Continue to ${name}`,
      signingIn: (name: string) => `Opening ${name}…`,
      tokenTitle: (name: string) => `Connect ${name}`,
      replaceTitle: (name: string) => `Replace the token for ${name}`,
      tokenHint: (name: string) =>
        `Create a personal access token in ${name} and paste it here. Your agents then act there under your name.`,
      expiredHint: (name: string) =>
        `The saved token no longer works. Create a new personal access token in ${name} and paste it here.`,
      replaceHint: (name: string) =>
        `Create a new personal access token in ${name} and paste it here. It takes the place of the saved one.`,
      token: (name: string) => `Your ${name} token`,
      tokenKept: 'It is encrypted and not shown again.',
      tokenRequired: 'Paste a token first.',
      replace: 'Replace the token',
      /** Told in a toast: the dialog was closed before the answer came. */
      notSaved: (name: string, reason: string) => `The token for ${name} was not saved. ${reason}`,
    },
  },
  /** The page with the services, their tools and the person's sign-ins. */
  catalog: {
    title: 'Tools',
    hint: 'Services your agents can use, and how you are signed in to each. Agents act under your name.',
    empty: 'No services yet',
    emptyHint: 'An administrator has not added any services yet, or none are open to you.',
    tools: (n: number) => `${formatCount(n)} ${plural(n, { one: 'tool', other: 'tools' })}`,
    /** While a search lists only some of them. */
    toolsFound: (n: number, total: number) =>
      `${formatCount(n)} of ${formatCount(total)} ${plural(total, { one: 'tool', other: 'tools' })}`,
    toolsAria: (tools: string, name: string) => `${tools}, ${name}`,
    toolPages: (name: string) => `Pages of ${name} tools`,
    noTools: 'No tools',
    kinds: { reads: 'Only reads', changes: 'May make changes', deletes: 'Can delete data' },
    states: {
      ready: 'Connected',
      expired: 'Sign-in expired',
      missing: 'Not connected',
      shared: 'Works right away',
    },
    signInAgain: 'Sign in again',
    signInAgainAria: (name: string) => `Sign in again to ${name}`,
    search: 'Find a tool or a service',
    show: 'Show',
    showAll: 'All',
    showOnly: { ready: 'Ready', need: 'Needs sign-in' },
    noun: (n: number) => plural(n, { one: 'service', other: 'services' }),
    toolNoun: (n: number) => plural(n, { one: 'tool', other: 'tools' }),
    nothingFound: 'Nothing found',
    nothingFoundHint: 'Nothing matches the search and filters.',
    clearFilters: 'Clear filters',
    /** While a request that failed is made again. */
    toolsComing: 'Still loading the tools…',
    signInsComing: 'Still loading your sign-ins…',
    toolsFailed: 'The tools could not be loaded',
    toolsStale: 'This list may be out of date',
    signInsFailed: 'Your sign-ins could not be loaded',
    signInsStale: 'Your sign-ins may be out of date',
  },
  servers: {
    title: 'Servers',
    create: 'Add a server',
    empty: 'No servers yet',
    emptyHint: 'Add your first MCP server.',
    columns: {
      name: 'Name',
      status: 'Status',
    },
    /** The page with all servers. */
    list: {
      description: 'MCP servers behind the gateway. Each brings its tools.',
      columns: {
        server: 'Server',
        state: 'State',
        access: 'Who can use it',
        signIn: 'People sign in with',
        tools: 'Tools',
        updated: 'Tools updated',
      },
      /** Shorter names of columns, in front of the value on a phone. */
      phone: { access: 'Open to', signIn: 'Sign-in', updated: 'Updated' },
      states: {
        working: 'Working',
        needsKey: 'Needs a key',
        failed: 'Tool update failed',
        needsSignIn: "Needs an admin's sign-in",
        notUpdated: 'Not updated yet',
        off: 'Turned off',
      },
      signIn: {
        oauth_user: 'Their own account',
        pat_user: 'Their own token',
        shared_secret: 'A shared key',
        none: 'No sign-in',
      },
      everyone: 'Everyone',
      /** A group that is itself named "Everyone", in the filter. */
      group: (name: string) => `${name} (group)`,
      /** After the first groups of a long list: "a, b, c and 27 more". */
      and: 'and',
      more: (n: number) => `${n} more`,
      people: (n: number) => `${n} ${plural(n, { one: 'person', other: 'people' })}`,
      /** Before the time of an attempt that failed. */
      tried: 'Tried',
      never: 'Never',
      search: 'Find a server',
      anyState: 'Any state',
      anyAccess: 'Any access',
      signInFilter: 'Sign-in',
      anySignIn: 'Any sign-in',
      noun: (n: number) => plural(n, { one: 'server', other: 'servers' }),
      /** Over the error, when only a refresh failed. */
      stale: 'This list may be out of date',
      nothingFound: 'Nothing found',
      nothingFoundHint: 'Nothing matches the search and filters.',
      clearFilters: 'Clear filters',
    },
    /** The page of one server. */
    page: {
      tabsLabel: 'Parts of the server',
      tabs: { tools: 'Tools', access: 'Access', settings: 'Settings' },
      address: 'Address',
      prefix: 'Prefix',
      protocol: 'MCP protocol',
      toolsUpdated: 'Tools updated',
      /** Before the time of an attempt that failed. */
      toolsTried: 'Tools tried',
      toolsNever: 'Tools never updated',
      update: 'Update tools',
      updating: 'Updating…',
      updated: (added: number, changed: number, removed: number) =>
        `Tools updated: ${formatCount(added)} added, ${formatCount(changed)} changed, ${formatCount(removed)} removed`,
      updateFailed: 'The tools could not be updated',
      /** The answer was lost: the update may have worked, or may still. */
      updateNotConfirmed: 'The gateway did not confirm the update',
      tried: 'Tried',
      openSettings: 'Open settings',
      needsKey: 'This server needs a key',
      needsKeyHint: 'Agents cannot use it until you enter the key in Settings.',
      signInTitle: (server: string) => `Sign in to ${server} to load its tools`,
      /** By how people sign in. */
      signInHint: {
        oauth_user:
          'People use this server with their own account, so the gateway reads its tools as an administrator. Sign in on the Tools page, come back and press “Update tools”.',
        pat_user:
          'People use this server with their own token, so the gateway reads its tools as an administrator. Sign in on the Tools page, come back and press “Update tools”.',
      },
      signInOnTools: 'Sign in on Tools',
      isOff: 'This server is turned off',
      isOffHint: 'Agents do not see its tools, and they are not updated. The settings are kept.',
      turnOn: 'Turn on',
      turnOnFailed: 'The server could not be turned on',
      turnOffTitle: 'Turn off the server',
      turnOffHint:
        'Its tools disappear for every agent at once. The settings, the access and people’s sign-ins stay, and you can turn it on again.',
      turnOff: 'Turn off',
      turnOffQuestion: (server: string) => `Turn off ${server}?`,
      turnOffDescription:
        'Its tools disappear for everyone until you turn it on again. Settings stay.',
      statusChanged: { active: 'The server is turned on', disabled: 'The server is turned off' },
      /** Over the error, when only a refresh failed. */
      stale: 'This page may be out of date',
      failed: 'This server could not be loaded',
      notFound: 'Server not found',
      notFoundHint: 'The address is wrong, or the server is gone.',
      all: 'All servers',
      unsaved: 'unsaved changes',
      /** Somebody else changed what is edited here. */
      changed: {
        title: 'Someone else changed this server meanwhile',
        overwrite: 'Save over it',
        drop: 'Drop my changes',
      },
      access: {
        title: (server: string) => `Who can use ${server}`,
        hint: 'For anyone else the server does not exist: agents do not find its tools.',
        legend: 'Who can use it',
        all: 'Everyone who can sign in',
        some: 'Only some groups and people',
        admins: 'Administrators can use every server that is turned on.',
        knowsNobody: (groups: string[]) =>
          `The gateway knows nobody in ${groups.map((group) => `“${group}”`).join(' or ')} whose account is turned on. Check the spelling.`,
        save: 'Save access',
        undo: 'Undo',
        saved: 'Access saved',
        nowOpenTo: (names: string[]) =>
          `Now it is open to ${names.join(', ')}. Saving replaces that with what you chose here.`,
        everyone: 'everyone',
        notSaved: 'The access was not saved',
        /** The version was refused, and then the server could not be read. */
        conflictUnread:
          'The server was changed meanwhile, and its new state could not be loaded. What you chose is still here.',
        /** The answer was lost, or it was a failure of the gateway after which it could not be read. */
        notConfirmed: 'The gateway did not confirm the change',
        notStored:
          'The server still had the earlier access when this page asked again. Save once more.',
        notKnown:
          'The access may or may not be saved: the page could not ask again. What you chose is still here.',
        own: (n: number) =>
          `${formatCount(n)} ${plural(n, { one: 'tool has its', other: 'tools have their' })} own access`,
        ownHint: 'A tool can be narrower than the server, never wider: a person needs both.',
        showOwn: (n: number) => plural(n, { one: 'Show it', other: 'Show them' }),
      },
      check: {
        title: 'Check one person',
        field: 'A person or a service account',
        hint: 'The gateway says whether the server is open to them, and why.',
        can: 'Can use it',
        cannot: 'Cannot use it',
        /** The same once the account is let in again; `when` is "With access back". */
        later: (when: string, can: boolean) => `${when}: ${can ? 'can' : 'cannot'} use it`,
        /** The account is turned off, blocked or refused by the provider. */
        accountOff: 'The gateway lets this account in nowhere now',
        nothing: 'The gateway said nothing about this server',
        tools: (n: number, of: number) => {
          const tools = `${formatCount(of)} ${plural(of, { one: 'tool', other: 'tools' })} that agents see`;
          if (n < of) return `${formatCount(n)} of the ${tools}`;
          return of === 1 ? `The ${tools}` : `All ${tools}`;
        },
        bySaved: 'By the saved access, not by your changes here.',
      },
      settings: {
        about: 'About',
        limits: 'Limits and new tools',
        save: 'Save settings',
        undo: 'Undo',
        clean: 'The settings are saved.',
        unsaved: 'You have unsaved changes.',
        /** Instead of it, while somebody else's change waits for a decision. */
        decide: 'Choose at the end of the settings what to keep.',
        saved: 'Settings saved',
        differs: (labels: string[]) =>
          `Different now: ${labels.join(', ')}. “Save over it” replaces that with what you see here.`,
        /** The version was refused twice, and the settings are the same. */
        savedAgain:
          'It was saved while your change was on its way. “Save over it” sends what you see here.',
        notSaved: 'The settings were not saved',
        conflictUnread:
          'The server was changed meanwhile, and its new state could not be loaded. Your changes are still here.',
        notConfirmed: 'The gateway did not confirm the change',
        notStored:
          'The server still had the earlier settings when this page asked again. Save once more.',
        notKnown:
          'The settings may or may not be saved: the page could not ask again. Your changes are still here.',
        /** By what the server keeps for everyone: a shared key or the client secret of OAuth. */
        secret: {
          shared: secretTexts('key'),
          oauth: secretTexts('client secret'),
        },
        enterSecretAgain: 'Enter it again.',
        enterAgain: 'Enter it again and save.',
        otherIsSaved: 'The one saved now is not the one you typed. Enter yours again and save.',
        sameMoment: 'The server was changed at the same moment',
        movedMeanwhile:
          'Somebody else changed how people sign in here or the address. Look at the settings, then enter it again.',
        notRead: 'The page could not check that the address is still the same. Enter it again.',
      },
    },
    /** The page that adds one, in three steps. */
    add: {
      steps: 'Steps',
      names: { address: 'Address', signIn: 'Sign-in', access: 'Access' },
      titles: {
        address: 'Where is the server?',
        signIn: 'How do people sign in to it?',
        access: 'Who can use it?',
      },
      /** For a screen reader, before the title of a step. */
      stepOf: (n: number, of: number) => `Step ${n} of ${of}:`,
      server: 'Server',
      urlExample: 'https://mcp.example.com/mcp',
      nameExample: 'YouTrack',
      descriptionExample: 'Issues and boards',
      descriptionHint: 'Optional. People see it on the Tools page.',
      /** Without a prefix there is no example. */
      prefixHint: (prefix: string | null) =>
        `Starts the name of every tool${prefix === null ? '' : `: ${prefix}.get_issue`}. It cannot be changed later.`,
      me: 'Only me and other administrators, for now',
      meHint: 'Try it first, then open it on the Access tab.',
      someHint: 'Administrators can use it too.',
      newToolsHint: 'The first ones too: agents see nothing until you show the tools.',
      limits: 'Limits',
      back: 'Back',
      next: 'Continue',
      submit: 'Add the server',
      adding: 'Adding and loading tools…',
      takesTime: 'This can take a minute.',
      added: (server: string) => `${server} added`,
      notAdded: 'The server was not added',
      stillHere: 'What you entered is still here.',
      /** The answer was lost, or the gateway failed after it may have added the server. */
      notConfirmed: 'The gateway did not confirm that it added the server',
      there: (prefix: string) =>
        `A server with the prefix “${prefix}” is there now. It may be the one you were adding, or somebody else’s.`,
      open: (prefix: string) => `Open ${prefix}`,
      notThere: (prefix: string) =>
        `There was no server with the prefix “${prefix}” when this page asked again. Try once more.`,
      notKnown:
        'It may or may not be added: this page could not ask again. Look at the list of servers before you try once more.',
      /** What became of the secret that was sent, by what it is. */
      secretGone: {
        shared: 'The key you typed is not kept after an attempt. Enter it again.',
        oauth: 'The client secret you typed is not kept after an attempt. Enter it again.',
      },
      /** The same on the other steps. */
      secretGoneThere: {
        shared:
          'What you entered is still here, but not the key. Enter it again on the Sign-in step.',
        oauth:
          'What you entered is still here, but not the client secret. Enter it again on the Sign-in step.',
      },
      secretAgain: 'Type it, or press “Continue” to go on without it',
      leaveTitle: 'Leave while the server is being added?',
      leaveHint:
        'The gateway goes on with it. Look at the list of servers later to see whether it was added.',
    },
  },
  tools: {
    columns: {
      select: 'Select',
      name: 'Tool',
      effect: 'What it does, as the server says',
      access: 'Who can use it',
      seen: 'Agents see it',
    },
    /** Shorter names of columns, in front of the value on a phone. */
    phone: { effect: 'Effect', access: 'Open to' },
    seenAria: (name: string) => `Agents see ${name}`,
    hiddenSaved: 'Tool visibility updated',
    search: 'Find a tool',
    noun: (n: number) => plural(n, { one: 'tool', other: 'tools' }),
    // The server says so about its own tool; nothing checks it.
    effects: {
      reads: 'Only reads',
      changes: 'May make changes',
      deletes: 'Can delete data',
      unsaid: 'Not said',
    },
    effectNote:
      'What a tool does is what the server says about it. The gateway does not check that.',
    filters: {
      effect: {
        label: 'What it does',
        any: 'Any effect',
        options: { reads: 'Only reads', deletes: 'Can delete data', unsaid: 'Not said' },
      },
      seen: {
        label: 'Agents',
        any: 'Seen and hidden',
        options: { seen: 'Agents see it', hidden: 'Hidden' },
      },
      rule: {
        label: 'Who can use it',
        any: 'Any access',
        options: { same: 'Same as the server', own: 'Its own access' },
      },
      checks: {
        label: 'Checks',
        any: 'Any check result',
        options: { found: 'Checks found something' },
      },
    },
    selectAll: 'Select all',
    selectPage: 'Select this page',
    selectFound: (n: number) => `Select all ${formatCount(n)} found`,
    selectAria: (name: string) => `Select ${name}`,
    selected: (n: number) => `${formatCount(n)} selected`,
    editAccess: 'Who can use them',
    hide: 'Hide',
    show: 'Show',
    changeFailed: 'The tools could not be changed',
    /** The answer was lost. */
    maybeChanged: 'The tools may have been changed',
    /** A change of many tools takes several requests, and a later one failed. */
    partlyChanged: (done: number, total: number) =>
      `${formatCount(done)} of ${formatCount(total)} tools were changed`,
    /** The same, when the failed request got no answer. */
    partlyChangedAtLeast: (done: number, total: number) =>
      `At least ${formatCount(done)} of ${formatCount(total)} tools were changed`,
    failed: 'The tools could not be loaded',
    /** Why there are none. */
    none: {
      title: 'This server has no tools',
      lastBroughtNone: 'The last update worked and brought none.',
      successBroughtNone: 'The last successful update brought none.',
      yet: 'No tools yet',
      signIn: 'They appear after you sign in and update them.',
      update: 'They appear after a successful update.',
    },
    allHidden: 'Agents see none of these tools',
    allHiddenHint:
      'All of them are hidden. Check them, select the ones you trust and press “Show”.',
    flagged: (n: number) =>
      `The content checks found something in ${formatCount(n)} ${plural(n, { one: 'tool', other: 'tools' })}`,
    flaggedSeen: 'Agents still see a tool with a finding, unless it is hidden.',
    flaggedHint: 'Read the findings and hide a tool you do not trust.',
    showFlagged: (n: number) => plural(n, { one: 'Show it', other: 'Show them' }),
    ownAccess: 'Some tools have their own access',
    ownAccessHint:
      'It belongs to the name of a tool. If the server renames the tool, everyone the server is open to can use it.',
    /** By the name of the switch in Settings (`form.newTools`), as in `accessNote`. */
    hideNew: 'Hide new tools until I check them',
    people: (n: number) => `${n} ${plural(n, { one: 'person', other: 'people' })}`,
    accessTitle: (n: number) =>
      `Who can use ${formatCount(n)} ${plural(n, { one: 'tool', other: 'tools' })}`,
    accessHint:
      'This narrows the access of the server: a person needs both. Administrators may use all that are not hidden.',
    accessLegend: 'Who can use them',
    accessInherit: 'Same as the server',
    accessSome: 'Only some groups and people',
    accessSomeHint: 'To anyone else these tools do not exist.',
    accessNote:
      'The access belongs to the name of a tool: a tool that the server renames does not have it any more. “Hide new tools until I check them” in Settings protects from that.',
    accessMixed:
      'The tools you picked have different access now. Saving replaces it for all of them.',
    accessOutside: (groups: string[]) =>
      `The server is not open to ${groups.join(', ')}. Its access is not widened here: people of ${plural(groups.length, { one: 'this group', other: 'these groups' })} get the tools only if something else opens the server to them.`,
    accessSaved: 'Tool access updated',
  },
  form: {
    slug: 'Prefix',
    name: 'Name',
    description: 'Description',
    descriptionHint: 'People see it on the Tools page.',
    url: 'Address',
    urlHint: 'The Streamable HTTP address of the MCP server.',
    signIn: 'How people sign in',
    signInHints: {
      oauth_user: 'Each person signs in at the service. It knows who acts.',
      pat_user: 'Each person pastes a token they made at the service.',
      shared_secret: 'One key for everyone. The service cannot tell people apart.',
      none: 'The gateway sends no key.',
    },
    /** How the gateway shows a server the key or the token of a person. */
    sent: {
      key: {
        title: 'How the key is sent',
        hint: 'It must contain {secret}, which stands for the key.',
      },
      token: {
        title: 'How the token is sent',
        hint: 'It must contain {secret}, which stands for the token.',
      },
    },
    header: 'Header',
    template: 'Value',
    sharedKey: {
      label: 'Key',
      hint: 'Encrypted, and never shown again.',
      cleared:
        'The address changes, so saving clears the key: it is never sent to a new address. Enter it again here to keep the server working.',
      wasCleared:
        'The saved one was cleared, because the address or the way of signing in changed. Agents cannot use this server until you enter the key.',
    },
    clientSecret: {
      label: 'Client secret',
      hint: 'Most services refuse every sign-in without it.',
      cleared:
        'Where the client secret is sent changes, so saving clears it. Enter it again here to keep the sign-in working.',
      wasCleared:
        'The saved one was cleared, because the way of signing in or the place it is sent to changed. Enter it again and save.',
    },
    secretSet: 'Saved',
    secretKeepHint: 'Leave empty to keep the saved one.',
    secretBlank: 'It cannot be only spaces',
    clientSecretMissing: 'Go on without one only if the service gave you none.',
    kindClearsKey: 'Another way of signing in clears the saved key.',
    kindClearsSecret: 'Another way of signing in clears the saved client secret.',
    registerTitle: '1. Register the gateway at the service',
    registerHint:
      'Make an OAuth application there and give it this callback address, exactly as written.',
    callbackUrl: 'Callback address',
    copyTitle: '2. Copy what the service gives you',
    clientId: 'Client ID',
    authorizeUrl: 'Authorize address',
    authorizeUrlHint: 'Where people are sent to sign in.',
    tokenUrl: 'Token address',
    tokenUrlHint: 'Where the gateway gets and renews the sign-in.',
    scopes: 'Scopes',
    scopesHint: 'What agents may do there. Separated by spaces or commas; openid is not supported.',
    moreOauth: 'More OAuth settings',
    revokeUrl: 'Revoke address',
    revokeUrlHint: 'Optional. Called when a person disconnects.',
    extraParams: 'Extra parameters of the authorize address',
    extraParamsHint: 'For example access_type = offline. One that is empty is left out.',
    paramNameless: 'Enter a name or remove it',
    addParam: 'Add a parameter',
    paramKey: (n: number) => `Name ${n}`,
    paramValue: (n: number) => `Value ${n}`,
    removeParam: (n: number) => `Remove parameter ${n}`,
    groupsPlaceholder: 'e.g. mcp-users or local:ops',
    useGroup: (name: string) => `Add "${name}"`,
    removeGroup: (name: string) => `Remove group ${name}`,
    accessEmpty: 'List at least one group or person',
    timeout: 'Stop waiting for a call after, seconds',
    timeoutHint: 'From 1 to 600. Empty means 120.',
    timeoutRange: 'From 1 to 600 seconds, with at most three decimals',
    dailyLimit: 'Calls a day for each person',
    dailyLimitHint: 'Empty means no limit.',
    newTools: 'Hide new tools until I check them',
    newToolsHint: 'A tool the server adds later stays hidden until you show it.',
    dailyLimitRange: 'Enter a whole number from 1 to 100,000',
    required: 'Required field',
    invalidUrl: 'Enter a valid http(s) address',
    tooSmall: 'Value is too small',
    tooBig: 'Value is too large',
    invalid: 'Invalid value',
    slugTaken: 'Another server has this prefix',
    slugInvalid: '2 to 32 lowercase letters, digits and dashes, starting with a letter',
  },
  users: {
    title: 'People',
    description: 'Who can sign in, and what their agents may use.',
    empty: 'No people yet',
    emptyHint: 'Whoever signs in shows up here.',
    failed: 'The people could not be loaded',
    /** Over the error, when only a refresh failed. */
    stale: 'This list may be out of date',
    search: 'Find by name, email or ID',
    noun: (n: number) => plural(n, { one: 'person', other: 'people' }),
    columns: {
      name: 'Name',
      state: 'State',
      role: 'Role',
      groups: 'Groups',
      lastLogin: 'Last sign-in',
    },
    states: {
      active: 'Active',
      refused: 'Access refused',
      blocked: 'Blocked',
      offByProvider: 'Turned off by the provider',
      off: 'Turned off',
    },
    roles: { admin: 'Administrator', member: 'Member' },
    managedBy: 'Managed by',
    managers: { provider: 'Your identity provider', gateway: 'This gateway' },
    managed: 'Managed by the provider',
    anyState: 'Any state',
    anyRole: 'Any role',
    anyGroup: 'Any group',
    managedByAnyone: 'Managed by anyone',
    group: 'Group',
    noGroup: 'No group',
    noGroups: 'None',
    never: 'Never',
    /** The groups of this gateway did not come: only the others are known. */
    localGroupsFailed: 'The groups kept by this gateway could not be loaded',
    localGroupsStale: 'The groups kept by this gateway may be out of date',
    maybeMoreGroups: 'and maybe others',
    groupsUnknown: 'Not known',
    cannotFilter: 'Cannot tell who that is',
    cannotFilterHint: 'It takes the latest groups, which could not be loaded.',
    /** The latest list did not come, and the one before it has no rows to show. */
    earlierEmpty: 'The earlier list was empty',
    earlierNothingFound: 'Nothing found in the earlier list',
    earlierHint: 'The latest list could not be loaded, and it may differ.',
    /** Why a person may use a server, or may not. */
    why: {
      off: 'The server is turned off',
      admin: 'Open to administrators',
      everyone: 'Open to everyone',
      through: (groups: string[], named: boolean) =>
        `Through ${[...groups.map((g) => `group ${g}`), ...(named ? ['named in its access'] : [])].join(', ')}`,
      named: 'Named in its access',
      notIn: (groups: string[]) => {
        const last = groups.length > 3 ? `${groups.length - 2} more` : groups.at(-1);
        const first = groups.slice(0, groups.length > 3 ? 2 : -1);
        return `Not in ${first.length > 0 ? `${first.join(', ')} or ` : ''}${last}`;
      },
      noReason: 'The server gave no reason',
      notNamed: 'Not named in its access',
      providerOnly: 'Only groups from the identity provider count for this person',
      /** What would tell more did not come. */
      noAccess: 'Its access does not let them in',
    },
    /** The parts of the page of one person or service account. */
    servers: {
      title: 'Servers',
      columns: { server: 'Server', access: 'Access', why: 'Why', tools: 'Tools' },
      /** In place of "Access" while the account itself lets nobody in: the rows speak of then. */
      later: { person: 'With access back', service: 'Once turned on' },
      can: 'Can use',
      cannot: 'Cannot use',
      any: 'Can and cannot use',
      count: (n: number, of: number) => `Can use ${n} of ${of}`,
      countLater: (when: string, n: number, of: number) => `None now. ${when}: ${n} of ${of}`,
      tools: (n: number, of: number) =>
        n === of ? formatCount(n) : `${formatCount(n)} of ${formatCount(of)}`,
      emptyHint: 'What the gateway connects to shows up here.',
      cannotTell: 'Cannot tell which those are',
      cannotTellHint: 'It takes the latest list, which could not be loaded.',
      pages: 'Pages of servers',
      failed: 'What this account can use could not be loaded',
      stale: 'What this account can use may be out of date',
    },
    tokens: {
      title: 'Tokens',
      browserAgents: 'Agents connected through the browser have no token and are not listed here.',
      /** Its owner is refused: the token itself is neither revoked nor expired. */
      notNow: 'Does not work now',
      none: 'No tokens that work',
      earlierNone: 'None that work in the earlier list',
      failed: 'The tokens could not be loaded',
      stale: 'The tokens may be out of date',
    },
    week: {
      none: 'No calls.',
      calls: 'Calls',
      didNotWork: 'What did not work',
      changes: 'Changes',
      changesAndSignIns: 'Changes and sign-ins',
    },
    groupsPanel: {
      title: 'Groups',
      /** Of a person whom the provider manages. */
      provider: 'From your identity provider',
      /**
       * Of anybody else: the operator's setup gives groups too, also without a provider, and the API
       * does not say where one came from.
       */
      providerOrOperator: 'From your provider or the operator',
      /** Of a service account. */
      own: 'Its own',
      gateway: 'Kept by this gateway',
      change: 'Change',
      upToDate: 'The provider keeps them up to date.',
      signInUpdates: 'A sign-in through your identity provider updates them.',
      noAccess: 'They give no access while the identity provider manages this person.',
      addPerson: 'Add them on the Groups page.',
      addService: 'Add it on the Groups page.',
    },
    /** The page of one person. */
    pageStale: 'This page may be out of date',
    notFound: 'Person not found',
    notFoundHint: 'The address may be wrong.',
    /** Why a person has no access. */
    notes: {
      blocked: {
        title: 'An administrator blocked this person',
        hint: 'The identity provider cannot lift a block. Unblock to let them in again, unless the provider has turned them off too.',
      },
      offByProvider: {
        title: 'Your identity provider turned this person off',
        hint: 'While the provider manages them, only it can turn them on again. Block them to keep them out even if it does.',
      },
      off: {
        title: 'This person is turned off',
        hint: 'Their sessions ended, their tokens were revoked and their sign-ins to services were deleted. Once turned on, they sign in and connect again.',
      },
    },
    /** The same for `refused`; `also` goes under a stronger state, `short` into the list. */
    refusal: {
      signIn: {
        title: 'Your identity provider refused the last sign-in',
        hint: 'Their tokens and sessions do not work until a sign-in succeeds. Nothing was deleted. Usually a group is missing: restore it at the provider.',
        also: 'The identity provider also refused their last sign-in: even with access back, nothing works until a sign-in succeeds.',
        short:
          'The identity provider refused their last sign-in. Their tokens and sessions are refused until they sign in again.',
      },
      // Once the directory has sent their groups, only new groups from it give access back and a
      // sign-in does not. The API does not say whether it has: the words hold in both cases.
      managed: {
        title: 'The identity provider last gave this person no access',
        hint: 'Their tokens and sessions do not work. Nothing was deleted. Usually the login group is missing: restore it at the provider. If the provider does not send groups, they also have to sign in again.',
        also: 'The identity provider also gave them no access by their groups: nothing works until the login group is restored there. If the provider does not send groups, they also have to sign in again.',
        short:
          'The identity provider last gave this person no access: usually the login group is missing there. Their tokens and sessions are refused.',
      },
    },
    account: {
      title: 'Account',
      noEmail: 'No email',
      managedByProvider: 'Your identity provider: name, email, groups and role change only there',
      firstSeen: 'First seen',
      self: 'This is you. Another administrator can turn you off.',
      selfManaged: 'This is you. Another administrator can block you.',
    },
    subTitle: 'Subject (sub)',
    managedByIdpHint:
      'The identity provider keeps this person through SCIM: their name, email, groups, role and whether they are enabled change only there. Local groups and grants by name give them no access while they are managed.',
    turnOff: {
      off: 'Turn off',
      on: 'Turn on',
      title: (name: string) => `Turn off ${name}?`,
      description:
        'Their sessions end, their tokens are revoked and their sign-ins to services are deleted. Turning them on again brings none of it back.',
      offToast: 'The person is turned off',
      onToast: 'The person is turned on',
    },
    /** The same for a person whom the identity provider manages. */
    blocking: {
      off: 'Block',
      on: 'Unblock',
      title: (name: string) => `Block ${name}?`,
      description:
        'Their sessions end, their tokens are revoked and their sign-ins to services are deleted. The identity provider cannot lift a block.',
      offToast: 'The person is blocked',
      onToast: 'The person is unblocked',
    },
    unlink: 'Unlink from the provider',
    unlinkConfirm: 'Unlink',
    unlinkTitle: (name: string) => `Unlink ${name} from the identity provider?`,
    unlinkDescription:
      'The gateway will manage this person from now on; if the identity provider provisions them again they are linked again.',
    unlinkedToast: 'Unlinked',
  },
  people: {
    placeholder: 'Search by name',
    empty: 'Nobody matches',
    serviceAccount: 'service account',
    disabled: 'disabled',
    remove: (name: string) => `Remove ${name}`,
  },
  groups: {
    title: 'Groups',
    description:
      'A server can be open to some groups only. Here are the groups that this gateway keeps, and those that people and service accounts have.',
    createHint:
      'Local groups are kept by the gateway, not by your identity provider. Their members get the group among their groups, so a server open to local:<name> is open to them. People managed by the identity provider through SCIM get no access from local groups.',
    empty: 'No groups yet',
    emptyHint: 'The groups that people and service accounts have show up here.',
    search: 'Find a group',
    noun: (n: number) => plural(n, { one: 'group', other: 'groups' }),
    anyKeeper: 'Kept by anyone',
    keepers: {
      gateway: 'This gateway',
      provider: 'Provider or operator',
      accounts: 'Set on service accounts',
    },
    usersFailed: 'The people and service accounts could not be loaded',
    usersStale: 'Who has which group may be out of date',
    serversFailed: 'The servers could not be loaded',
    serversStale: 'Which servers name a group may be out of date',
    /** One of the lists did not come, or is an earlier one: nothing is said to be missing. */
    nounLoaded: (n: number) => `${plural(n, { one: 'group', other: 'groups' })} loaded`,
    partialEmpty: 'No groups in what was loaded',
    partialNothingFound: 'Nothing found in what was loaded',
    partialNotFound: 'Not in what was loaded',
    partialHint: 'Something is not loaded or may be out of date, so there may be more.',
    notFound: 'Group not found',
    notFoundHint: 'This gateway does not keep it, and nobody here has it.',
    create: 'New group',
    createTitle: 'New group',
    name: 'Name',
    namePlaceholder: 'local:ops',
    nameHint: 'local: and lower-case words joined by dashes, for example local:ops-team.',
    nameRequired: 'Enter a name',
    submit: 'Create',
    submitting: 'Creating…',
    createdToast: 'Group created',
    columns: {
      name: 'Group',
      keptBy: 'Kept by',
      members: 'Known members',
      servers: 'Named in the access of',
    },
    noServer: 'No server',
    fromOutside:
      'People have it from the identity provider or from the operator of the server. It cannot be changed here.',
    ofAccounts: 'The groups of a service account are changed on its own page.',
    serviceAccount: 'Service account',
    memberNoun: (n: number) => plural(n, { one: 'member', other: 'members' }),
    memberPages: 'Pages of members',
    members: 'Members',
    managedMembers: 'People whom your identity provider manages get nothing from this group.',
    notEverybody: 'Not everybody is loaded',
    saveMembers: 'Save members',
    savingMembers: 'Saving…',
    membersSavedToast: 'Members saved',
    /** In a toast, when the panel is closed already. */
    membersNotSaved: (name: string, reason: string) =>
      `The members of ${name} were not saved: ${reason}`,
    deleteGroup: 'Delete the group',
    delete: 'Delete',
    deleteTitle: (name: string) => `Delete group "${name}"?`,
    deleteDescription: 'Its members lose the group at once, and whatever only it opened to them.',
    deleteServers: (names: string[], known: boolean) =>
      `It is named in the access of ${names.join(', ')}${known ? '' : ' and maybe others'}.`,
    deleteNoServer: 'No server names it.',
    deleteServersUnknown: 'Which servers name it is not known now.',
    deleteMore: 'Tools, skills and folders may name it too.',
    deletedToast: 'Group deleted',
    notDeleted: (name: string, reason: string) => `The group ${name} was not deleted: ${reason}`,
  },
  serviceAccounts: {
    title: 'Service accounts',
    hint: 'Accounts for bots and CI jobs: they never sign in and act only through their API tokens.',
    description: 'For bots and CI jobs. They never sign in and work only through their tokens.',
    empty: 'No service accounts yet',
    emptyHint: 'Create one for a bot or a CI job.',
    failed: 'The service accounts could not be loaded',
    search: 'Find by name or ID',
    noun: (n: number) => plural(n, { one: 'service account', other: 'service accounts' }),
    create: 'New service account',
    createTitle: 'New service account',
    name: 'Name',
    namePlaceholder: 'e.g. CI Bot',
    nameRequired: 'Enter a name',
    groups: 'Groups',
    submit: 'Create',
    submitting: 'Creating…',
    createdToast: 'Service account created',
    tokensColumn: 'Tokens',
    /** Of one account. A token that was replaced does not count. */
    tokenNotes: {
      expired: (n: number) => (n === 1 ? 'One has expired' : `${n} have expired`),
      /** `date` is of the first. */
      expiring: (n: number, date: string) =>
        n === 1 ? `One expires on ${date}` : `${n} expire soon, the first on ${date}`,
      noneSoon: 'None expires soon',
      none: 'None',
    },
    /** The page of one account. */
    pageDescription: 'A service account: it never signs in and works only through its tokens.',
    notFound: 'Service account not found',
    sub: 'Account ID',
    created: 'Created',
    offNote: {
      title: 'This account is turned off',
      hint: 'Its tokens were revoked and its sign-ins to services were deleted. Once it is turned on, create a new token and connect the services again.',
    },
    groupsTitle: (name: string) => `Groups of ${name}`,
    groupsDescription: 'They decide which servers the account may use.',
    groupsDialogHint:
      'Groups whose names start with local: are not here: their members are changed on the Groups page.',
    localGroup: 'Its members are changed on the Groups page',
    savingGroups: 'Saving…',
    groupsSavedToast: 'Groups saved',
    connections: 'Sign-ins to services',
    connectionsHint:
      'These services need the account’s own sign-in. “Connect” opens the provider in this browser: sign in there as the bot, not as yourself.',
    noConnections: 'No service that this account can use needs a sign-in.',
    connectionsFailed: 'The sign-ins to services could not be loaded',
    connectionsStale: 'The sign-ins to services may be out of date',
    turnOff: {
      off: 'Turn off',
      on: 'Turn on',
      title: (name: string) => `Turn off ${name}?`,
      description:
        'Its tokens are revoked and its sign-ins to services are deleted. Turning it on again brings neither back.',
      offToast: 'The service account is turned off',
      onToast: 'The service account is turned on',
    },
    // The callback's codes that mean something else on an account's page: the admin's session is
    // fine there (the callback found it), the account is what refused.
    connectErrors: {
      unauthenticated:
        'The connection was not saved: the service account was turned off while it was being connected.',
      not_found:
        'The server is not available to this service account, or the account was turned off.',
    },
  },
  calls: {
    title: 'Call log',
    hint: 'Who called which tool, and how it ended. Arguments and results are never stored.',
    empty: 'No calls yet',
    emptyHint: 'A call shows up here when somebody’s agent uses a tool.',
    nothingFoundHint: 'No call matches the filters.',
    failed: 'The calls could not be loaded',
    stale: 'The calls may be out of date',
    anyServer: 'All servers',
    anyResult: 'Any result',
    didNotWork: 'Did not work',
    columns: {
      time: 'Time',
      who: 'Who',
      server: 'Server',
      tool: 'Tool',
      result: 'Result',
      took: 'Took',
    },
    ms: (n: number) => `${n} ms`,
    seconds: (n: string) => `${n} s`,
    outcome: {
      ok: 'Success',
      upstream_error: 'The server answered with an error',
      timeout: 'Timed out',
      transport_error: 'No answer from the server',
      'denied:not_found': 'No such tool',
      'denied:invalid_arguments': 'Wrong arguments',
      'denied:quota': 'Daily limit reached',
      'denied:needs_connection': 'Not signed in to the service',
      'denied:expired': 'Sign-in to the service expired',
      input_required: 'Waiting for input',
      task: 'Task started',
      cancelled: 'Task cancelled',
    } as Record<string, string>,
  },
  audit: {
    title: 'Audit',
    hint: 'What was changed and who signed in. Secrets are never recorded.',
    empty: 'No records yet',
    emptyHint: 'What is changed in the gateway shows up here, and who signs in.',
    nothingFoundHint: 'No record matches the filters.',
    failed: 'The records could not be loaded',
    stale: 'The records may be out of date',
    anything: 'All records',
    changes: 'All changes',
    groups: {
      servers: 'Servers and tools',
      people: 'People and groups',
      skills: 'Skills and folders',
      signIns: 'Sign-ins to the gateway',
      own: 'Tokens and sign-ins to services',
      keys: 'Keys and the log itself',
    },
    columns: {
      time: 'Time',
      who: 'Who',
      what: 'What',
      through: 'Through',
    },
    record: {
      when: 'When',
      who: 'Who',
      about: 'About',
      through: 'Through',
      ip: 'IP address',
      requestId: 'Request ID',
      action: 'Action',
      details: 'Details',
      none: 'None',
    },
    system: 'System',
    identityProvider: 'Identity provider',
    /** Who failed to sign in, or whose tokens were refused. */
    unknownActor: 'Not known',
    /** What was done, by the action of a record. What the record is about goes after it. */
    actions: {
      'server.create': 'Added a server',
      'server.update': 'Changed the settings of a server',
      'server.status': 'Turned a server on or off',
      'server.secret_set': 'Set the shared key of a server',
      'server.secret_clear': 'Cleared the shared key of a server',
      'server.new_tools': 'Changed what happens to new tools of a server',
      'server.sync': 'Tools updated',
      'tool.hide': 'Hid a tool',
      'tool.unhide': 'Showed a hidden tool',
      'tool.access': 'Changed who can use a tool',
      'user.create': 'Added a person',
      'user.provision': 'Added a person',
      'user.service_account_create': 'Created a service account',
      'user.enable': 'Enabled an account',
      'user.disable': 'Disabled an account',
      'user.block': 'Blocked a person',
      'user.unblock': 'Unblocked a person',
      'user.role_changed': 'Role changed',
      'user.groups_set': 'Set the groups of a service account',
      'user.rekey': 'Changed the sign-in ID of a person',
      /** By the identity provider, also when the record is of the person's own sign-in. */
      'user.groups_changed': 'Groups changed',
      'user.profile_changed': 'Name or email changed',
      'user.directory_linked': 'Linked a person to the identity provider',
      'user.directory_unlinked': 'Unlinked a person from the identity provider',
      'auth.access_suspended': 'Suspended access',
      'auth.access_restored': 'Restored access',
      'group.create': 'Created a group',
      'group.delete': 'Deleted a group',
      'group.members': 'Changed the members of a group',
      'folder.create': 'Created a folder',
      'folder.edit': 'Edited a folder',
      'folder.policy_set': 'Set the access rules of a folder',
      'folder.policy_clear': 'Removed the access rules of a folder',
      'folder.archive': 'Archived a folder',
      'folder.unarchive': 'Restored a folder',
      'folder.import': 'Imported a folder',
      'artifact.create': (kind: string) => `Created a ${kind}`,
      'artifact.publish': (kind: string) => `Published a new version of a ${kind}`,
      'artifact.submit': (kind: string) => `Submitted a change of a ${kind} for review`,
      'artifact.approve': (kind: string) => `Approved a change of a ${kind}`,
      /** By a reviewer, or by its author, who withdraws it: the record does not say which. */
      'artifact.reject': (kind: string) => `Closed an unpublished change of a ${kind}`,
      'artifact.move': (kind: string) => `Moved a ${kind} to another folder`,
      'artifact.restore': (kind: string) => `Restored an earlier version of a ${kind}`,
      'artifact.archive': (kind: string) => `Archived a ${kind}`,
      'artifact.unarchive': (kind: string) => `Restored a ${kind}`,
      'artifact.import': (kind: string) => `Imported a ${kind}`,
      /** The record does not say to whom. */
      'skillset.baseline_set': 'Changed who is given a skill',
      'skillset.baseline_remove': 'Stopped giving out a skill',
      'secrets.rotate': 'Rotated the encryption key',
      'secrets.key_check_reset': 'Reset the check of the encryption key',
      'scim.token_create': 'Created a SCIM token',
      'scim.token_revoke': 'Revoked a SCIM token',
      'scim.change_refused': 'Change by the identity provider refused',
      'auth.login': 'Signed in',
      'auth.login_failed': 'Could not sign in',
      'auth.logout': 'Signed out',
      'auth.logout_all': 'Signed out in every browser',
      'auth.link_issued': 'Created a sign-in link for a person',
      'auth.token_ip_locked': 'Too many refused tokens from an address',
      'scim.token_ip_locked': 'Too many refused SCIM tokens from an address',
      'token.create': 'Created a token',
      'token.rotate': 'Renewed a token',
      'token.revoke': 'Revoked a token',
      'oauth.grant': 'Allowed an agent',
      'oauth.deny': 'Refused an agent',
      'oauth.revoke': 'Disconnected an agent',
      'oauth.refresh_reuse': 'Disconnected an agent after its token was used twice',
      'connection.connect': 'Signed in to a service',
      'connection.pat_saved': 'Saved an access token for a service',
      'connection.disconnect': 'Disconnected a service',
      'connection.expired': 'Sign-in to a service expired',
      'audit.chain_started': 'Started the chain of audit records',
      'audit.chain_segment': 'Started a new part of the chain of audit records',
      'audit.pruned': 'Deleted old audit records',
      'audit.sink_failing': 'Audit records could not be sent',
      'audit.sink_recovered': 'Audit records are sent again',
      'audit.verified': 'Checked the audit log',
    },
    /** In place of the above where the record says more. */
    details: {
      turnedOn: 'Turned on a server',
      turnedOff: 'Turned off a server',
      newToolsHidden: 'New tools of a server now start hidden',
      newToolsShown: 'New tools of a server are now shown at once',
      syncFailed: 'Tools could not be updated',
      syncUnchanged: 'Tools checked, none changed',
      synced: (added: number, changed: number, removed: number) =>
        `Tools updated: ${[
          ...(added > 0 ? [`${formatCount(added)} added`] : []),
          ...(changed > 0 ? [`${formatCount(changed)} changed`] : []),
          ...(removed > 0 ? [`${formatCount(removed)} removed`] : []),
        ].join(', ')}`,
      toolOpened: 'Let everyone who can use its server use a tool',
      firstSignIn: 'Signed in for the first time',
      provisionedAgain: 'Updated a person',
      roles: {
        admin: 'Role changed to administrator',
        member: 'Role changed to member',
      } as Partial<Record<string, string>>,
      sameMembers: 'Saved the members of a group, none changed',
      createdForReview: (kind: string) => `Submitted a new ${kind} for review`,
      restoredForReview: (kind: string) => `Submitted an earlier version of a ${kind} for review`,
      rotatedInPart: 'Rotated the encryption key, but not for every secret',
      rotationTried: 'Tried to rotate the encryption key',
      noKeyCheck: 'Tried to reset the check of the encryption key, there was none',
      problemsFound: 'Checked the audit log, problems found',
      tokenForAccount: 'Created a token for a service account',
      connectedAccount: 'Signed a service account in to a service',
      savedForAccount: 'Saved an access token of a service account for a service',
      disconnectedAccount: 'Disconnected a service account from a service',
      disconnectedDisabled: 'Disconnected a service of an account that was disabled',
    },
    /** A tool and the server it is of. */
    toolOf: (server: string, tool: string) => `${tool} (${server})`,
    via: {
      session: 'Web session',
      token: 'API token',
      oauth: 'MCP client (OAuth)',
      scim: 'SCIM',
      cli: 'CLI',
      scheduler: 'Scheduler',
      system: 'System',
    },
    /** In the filter, where an action stands for all its records. */
    choices: {
      kind: 'skill or subagent',
      actions: {
        /** Also an update that failed or changed nothing. */
        'server.sync': 'Updated or checked the tools of a server',
        'user.provision': 'Added or updated a person with a command',
        'user.enable': 'Account enabled by the identity provider',
        /** An administrator's "enable" is written as this one. */
        'user.disable': 'Disabled or enabled an account',
      } as Partial<Record<string, string>>,
    },
  },
  diff: {
    status: {
      added: 'Added',
      removed: 'Removed',
      modified: 'Changed',
    },
    tooLarge: 'The changes are too large to show here.',
    /** Of a file that was added, removed or changed, and also when only the new or the old one is text. */
    notText: 'There are no lines to show: this file, or an earlier version of it, is not text.',
    summary: (n: Record<'added' | 'modified' | 'removed' | 'unchanged', number>) =>
      (
        [
          [n.added, 'added'],
          [n.modified, 'changed'],
          [n.removed, 'removed'],
          [n.unchanged, 'did not change'],
        ] as const
      )
        .filter(([count]) => count > 0)
        .map(
          ([count, what]) => `${count} ${plural(count, { one: 'file', other: 'files' })} ${what}`,
        )
        .join(', '),
    noChanges: 'These versions have the same content.',
  },
  checks: {
    title: 'Content checks',
    severity: { high: 'High', warning: 'Warning' },
    summary: (high: number, warnings: number) =>
      [
        ...(high > 0 ? [`${high} high`] : []),
        ...(warnings > 0
          ? [`${warnings} ${plural(warnings, { one: 'warning', other: 'warnings' })}`]
          : []),
      ].join(', '),
    hint: 'Automatic checks find some known tricks, not all. Read the content before you trust it.',
    truncated: (shown: number, total: number) => `Showing ${shown} of ${total} findings.`,
    foundNothing: 'Content checks found nothing',
    foundNothingHint: 'They know some tricks, not all.',
    /** After the name of the file. */
    line: (n: number) => `, line ${n}`,
    failed: (reason: string) =>
      // A server's reason may come without a full stop.
      `The content checks did not run: ${reason}${/[.!?]$/.test(reason) ? '' : '.'} Read the content before you trust it.`,
    showAll: (n: number) => `Show all ${n} findings`,
    hiddenCharacter: 'A character that is not visible in the text',
    found: (summary: string) => `Content checks: ${summary}.`,
  },
  editor: {
    editTitle: (slug: string) => `Edit ${slug}`,
    about: {
      skill: 'Write down how your team does something. Agents find it when a task needs it.',
      subagent: 'A ready-made helper that the main agent calls for one kind of work.',
    },
    slug: 'Name',
    slugHint: 'Lowercase letters, digits and hyphens. It cannot be changed later.',
    namePlaceholder: { skill: 'code-review', subagent: 'mr-reviewer' },
    slugRequired: 'Enter a name',
    slugInvalid: 'Only lowercase letters, digits and single hyphens between them, at most 64',
    slugTaken: 'A skill with this name already exists',
    folder: 'Folder',
    folderAudience: {
      everyone: 'Everyone who can sign in will see it.',
      restricted: 'Only some groups and people will see it.',
    },
    folderReview: 'A reviewer approves it first.',
    folderReviewAll: 'A reviewer approves it first. That holds for administrators too.',
    /** Without a review. */
    folderAtOnce: {
      skill: 'Agents can get it at once.',
      subagent: 'It can be installed at once.',
    },
    folderRequired: 'Choose a folder',
    noFolders: 'There is no folder you can publish into',
    noFoldersHint: 'Ask an administrator for the right to publish into a folder.',
    cannotPublish: 'You cannot publish into this folder',
    cannotPublishHint: (folder: string) =>
      `Ask an administrator for the right to publish into ${folder}.`,
    archived: {
      skill: 'This skill or its folder is archived',
      subagent: 'This subagent or its folder is archived',
    },
    archivedHint: 'Restore it to edit it.',
    baseFailed: 'The version you began with could not be loaded',
    /** Of a version that is not published, when its text does not come. */
    other: {
      waiting: {
        failed: 'The version that waits for review could not be loaded',
        notRead: 'The version that waits for review could not be loaded. Your text is still here.',
        noMore: 'That version no longer waits for review. Your text is still here.',
        /** A subagent whose text cannot be rebuilt from the diff. */
        lost: 'The text of the version that waits for review cannot be opened here',
        lostKept:
          'The text of the version that waits for review is too large to open here. Your text is still here.',
      },
      rejected: {
        failed: 'Your rejected version could not be loaded',
        notRead: 'Your rejected version could not be loaded. Your text is still here.',
        noMore: 'There is no rejected version to go on from now. Your text is still here.',
        lost: 'The text of your rejected version cannot be opened here',
        lostKept:
          'The text of your rejected version is too large to open here. Your text is still here.',
      },
    },
    lostHint: 'It is too large to compare, and its text is known here only from that comparison.',
    lostTemplate: 'Start from the template',
    /** To who asked for their rejected version: why the edit began with another text, and which. */
    noRejected: {
      none: 'There is no rejected version to go on from now, so you begin with',
      unchecked:
        'It could not be checked whether your rejected version is still there, so you begin with',
      began: {
        published: 'the published one.',
        waiting: 'the one that waits for review.',
        template: 'the template.',
      },
    },
    filesCount: (n: number) => `${n} ${plural(n, { one: 'file', other: 'files' })}`,
    editorLabel: (path: string) => `Contents of ${path}`,
    /** Against the version that the edit began with; nothing is said of what is the same. */
    fileState: { new: 'New', changed: 'Changed', uploaded: 'Uploaded' },
    newFile: {
      open: 'New file',
      path: 'Path',
      hint: 'Folders are made from the path, for example references/notes.md.',
      placeholder: 'references/notes.md',
      add: 'Add the file',
    },
    pathRequired: 'Enter a file path',
    pathExists: 'A file with this path already exists',
    upload: {
      open: 'Upload',
      title: 'Upload files',
      folder: 'Into the folder',
      folderHint: (entry: string) =>
        `Empty means next to ${entry}. A file with the same path is replaced.`,
      folderPlaceholder: 'assets',
      files: 'Files',
      limits: 'Up to 500 files, 1 MiB each, 10 MiB together.',
      refused: (file: string, why: string) => `${file}: ${why}`,
    },
    remove: (path: string) => `Remove ${path}`,
    notEditable:
      'This file is binary: it cannot be edited here. To replace it, upload a file with the same path.',
    uploadedFile: 'This file goes with the others when you send them.',
    message: 'What changed',
    messagePlaceholder: 'What changed and why',
    messagePlaceholderNew: 'What it is for',
    messageHint: (left: number, reviewed: boolean) =>
      `Optional. It stays in the history${reviewed ? ', and the reviewer reads it' : ''}. ${left} characters left.`,
    messageTooLong: 'This text is at most 2000 characters',
    /** What the button does by the rules of the folder; `save` while they are not known. */
    send: {
      publish: {
        button: 'Publish',
        running: 'Publishing…',
        over: (n: number) => `Publish over version ${n}`,
      },
      review: {
        button: 'Send for review',
        running: 'Sending…',
        over: (n: number) => `Send over version ${n}`,
      },
      save: {
        button: 'Save',
        running: 'Saving…',
        over: (n: number) => `Save over version ${n}`,
      },
    },
    cancel: 'Cancel',
    saved: (version: number) => `Version ${version} published`,
    created: 'Skill created',
    draftRestored: 'Your unsent changes are back.',
    drop: {
      them: 'Drop them',
      text: 'Drop my text',
      title: 'Drop your changes?',
      again: {
        published: 'You start again from the published version.',
        waiting: 'You start again from the version that waits for review.',
        rejected: 'You start again from the rejected version.',
        template: 'You start again from the template.',
      },
    },
    draftNotSaved:
      'Your browser refused to keep a draft of these changes: send them before you leave.',
    reuploadTitle: 'Upload these files again',
    reuploadMissing: 'What you send goes without them until you do.',
    reuploadBrowser: 'The browser keeps your text, but not uploaded files.',
    dismiss: 'Dismiss',
    nameMismatch: (entry: string, name: string, slug: string) =>
      `name in ${entry} is "${name}", not "${slug}": the server will refuse it.`,
    waits: {
      own: (day: string) => `Your version from ${day} waits for review`,
      of: (author: string, day: string) => `${author}’s version from ${day} waits for review`,
      unknown: (day: string) => `A version from ${day} waits for review`,
      itsText: 'You are changing its text.',
      version: (n: number, current: boolean) =>
        `You are changing version ${n}${current ? ', the published one' : ''}.`,
      anotherText: 'You are changing another text.',
      follows: {
        publish: 'Once you publish yours, the waiting version can only be rejected.',
        review: 'What you send replaces the waiting version.',
        save: '',
      },
      /** It was made from an older version than the published one. */
      stale: 'The waiting version can only be rejected now.',
      goOn: 'Continue from it',
      /** The server tells of it only its author and those who review. */
      maybe: 'If another version waits for review, yours replaces it.',
    },
    from: {
      waiting: 'You go on from the waiting version.',
      rejected: 'You go on from the rejected version.',
      /** It is no longer the one that the page tells of: there is another one by now, or none. */
      earlier: {
        waiting: 'You go on from a version that was sent for review earlier.',
        rejected: 'You go on from a version that was rejected earlier.',
      },
      older: (base: number, current: number) =>
        `It was ${madeFrom(base, current)} What you send replaces it whole.`,
      compare: (from: number, to: number) => `Compare versions ${from} and ${to}`,
      instead: (n: number) => `Start from version ${n} instead`,
    },
    conflict: (version: number) => `Version ${version} was published while you were editing`,
    conflictHint: 'Your text is still here. Look at what changed before you send yours over it.',
    viewChanges: 'What changed',
    conflictMissing: (version: number, paths: string[]) =>
      `Version ${version} no longer has ${paths.join(', ')}. Upload ${plural(paths.length, { one: 'it', other: 'them' })} again or remove ${plural(paths.length, { one: 'it', other: 'them' })} from the files.`,
    template: (slug: string) =>
      `---\nname: ${yamlString(slug)}\ndescription: What this skill does and when to use it\n---\n\n# ${slug}\n`,
    /** Of the editors; the two below are of every other page with unsaved changes. */
    leaveUnsent: {
      title: 'Leave without publishing?',
      description: 'What you changed here will be lost.',
    },
    leaveTitle: 'Leave without saving?',
    leaveDescription: 'Unsaved changes will be lost.',
    leaveConfirm: 'Leave',
    limits: {
      file: (path: string) => `${path} is larger than 1 MiB.`,
      total: 'The files together are larger than 10 MiB.',
      count: 'An artifact can hold at most 500 files.',
      subagent: 'SUBAGENT.md is larger than 64 KiB.',
    },
    paths: {
      empty: 'Enter a file path.',
      dotSegment: 'A path cannot contain "." or ".." folders.',
      badCharacter: 'A path cannot contain a double quote, a line break or a NUL character.',
      segmentTooLong: 'A folder or file name can be at most 100 characters long.',
      tooLong: 'A path can be at most 255 characters long.',
    },
  },
  subagentEditor: {
    tabs: 'Edit as',
    form: 'Form',
    raw: 'SUBAGENT.md',
    rawLabel: 'Contents of SUBAGENT.md',
    cannotSwitch: (error: string) => `The form cannot show this text: ${error}`,
    // Why SUBAGENT.md cannot be read into the form: word for word the server's refusals
    // (`internal/modules/artifacts/domain/kind_subagent.go`, `frontmatter.go`), so the form and a
    // save say the same thing. Keep them identical when the server's change.
    refusals: {
      tooLarge: (max: number) => `SUBAGENT.md exceeds ${max} bytes`,
      noFrontMatter: 'SUBAGENT.md must start with a frontmatter block delimited by ---',
      badYaml: (line: number | undefined) =>
        `SUBAGENT.md frontmatter is not valid YAML${line === undefined ? '' : ` (line ${line})`}`,
      notMapping: 'frontmatter must be a YAML mapping',
      unknownKey: (key: string) => `unknown frontmatter key "${key}"`,
      notStringList: (field: string) =>
        `frontmatter "${field}" must be a list of strings or a comma-separated string`,
      emptyEntry: (field: string) => `frontmatter "${field}" has an empty entry`,
      duplicates: (field: string) => `frontmatter "${field}" has duplicates`,
      blank: (field: string) => `frontmatter "${field}" must be a non-empty string`,
      descriptionTooLong: (max: number) => `frontmatter "description" exceeds ${max} characters`,
      noTools: 'frontmatter "tools" must not be empty',
      badTool: (tool: string) => `frontmatter "tools" has an invalid tool name "${tool}"`,
      badModel: (models: string) => `frontmatter "model" must be one of ${models}`,
      tooManySkills: (max: number) => `frontmatter "skills" has more than ${max} entries`,
      badSkill: (slug: string) => `frontmatter "skills" has an invalid slug "${slug}"`,
    },
    slugTaken: 'A subagent with this name already exists',
    description: 'When to call it',
    descriptionPlaceholder: 'Call when a merge request is ready and needs a first pass.',
    descriptionHint: 'The main agent reads this to decide. Say when to call it, not who it is.',
    descriptionTooLong: (max: number) => `This can be at most ${max} characters long.`,
    model: 'Model',
    tools: 'Tools it may use',
    allTools: 'All tools',
    allToolsHint: 'Whatever the main agent may use.',
    chosenTools: 'Only the chosen ones',
    toolsRequired: 'Choose at least one tool, or let it use all of them',
    otherTool: 'Another tool',
    otherToolPlaceholder: 'mcp__server__tool',
    otherToolHint:
      'A tool of an MCP server is written mcp__server__tool. Several at once: separated by commas.',
    addTool: 'Add',
    toolInvalid: 'A tool is a name like Read or an MCP tool like mcp__server__tool',
    toolDuplicate: 'This tool is already chosen',
    toolTwice: 'The same tool is written here twice',
    toolNotAdded: 'This is not added yet: press “Add”, or clear the field',
    removeTool: (tool: string) => `Remove ${tool}`,
    skills: 'Skills it loads',
    skillsPlaceholder: 'Add a skill…',
    skillsNone: 'No matching active skills',
    skillsHint: (max: number) => `Active skills only, at most ${max}.`,
    skillsFull: (max: number) => `A subagent can load at most ${max} skills.`,
    removeSkill: (slug: string) => `Remove ${slug}`,
    prompt: 'Instructions',
    created: 'Subagent created',
  },
} as const;
