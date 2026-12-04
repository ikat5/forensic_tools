// Every sentence of the Recover screens, for people who do not know disks:
// index card = inode, piece = block, diary = journal, fingerprint = SHA-256.
import { fmtSize } from '../util.js';

/** The file types: key, label, icon path, plural and singular in a sentence ("No deleted images found"). */
export const TYPES = [
  ['all', 'All Files', 'M4 4h7v7H4zM13 4h7v7h-7zM4 13h7v7H4zM13 13h7v7h-7z', 'files', 'file'],
  ['image', 'Images', 'M3 5h18v14H3zM3 16l5-5 4 4 3-3 6 6', 'images', 'image'],
  ['pdf', 'PDFs', 'M6 3h8l4 4v14H6zM14 3v4h4M9 13h6M9 17h4', 'PDFs', 'PDF'],
  ['document', 'Documents', 'M6 3h8l4 4v14H6zM9 9h6M9 13h6M9 17h6', 'documents', 'document'],
  ['sheet', 'Spreadsheets', 'M4 4h16v16H4zM4 10h16M4 15h16M10 4v16', 'spreadsheets', 'spreadsheet'],
  ['slides', 'Presentations', 'M3 4h18v12H3zM12 16v4M8 20h8', 'presentations', 'presentation'],
  ['archive', 'Archives', 'M4 7h16v13H4zM3 4h18v3H3zM10 11h4', 'archives', 'archive'],
  ['audio', 'Audio', 'M9 18V5l11-2v13M9 18a3 3 0 1 1-6 0 3 3 0 0 1 6 0zM20 16a3 3 0 1 1-6 0 3 3 0 0 1 6 0z', 'audio files', 'audio file'],
  ['video', 'Video', 'M3 6h13v12H3zM16 10l5-3v10l-5-3', 'videos', 'video'],
  ['other', 'Other', 'M6 3h8l4 4v14H6zM14 3v4h4', 'other files', 'other file'],
].map(([key, label, d, words, one]) => ({ key, label, d, words, one }));

/** The entry of a type key, or undefined. */
export const typeInfo = (key) => TYPES.find((t) => t.key === key);

export const num = (n) => Number(n).toLocaleString('en-US');
const count = (n, one, many) => `${num(n)} ${n === 1 ? one : many}`;
export const ofType = (n, t) => count(n, t.one, t.words);
/** "0.06 s", "0.8 s", "12.4 s" */
export const seconds = (ms) => `${(ms / 1000).toFixed(ms < 100 ? 2 : 1)} s`;
/** Disk sizes as people write them: 536870912 → "512 MB", 4096 → "4 KB". */
export const binSize = (n) => (n >= 2 ** 30 ? `${+(n / 2 ** 30).toFixed(1)} GB` : n >= 2 ** 20 ? `${+(n / 2 ** 20).toFixed(1)} MB` : `${+(n / 1024).toFixed(1)} KB`);

// ---------------------------------------------------------------- home

export const HOME = {
  title: 'Recover Deleted Files',
  sub: (file, size) => `Choose what to look for. The scan reads <strong>${file}</strong>${size ? ` (${size}, ext4)` : ''} block by block.<br>Nothing changes until you restore a file.`,
  source: 'Disk to scan',
  deep: 'Deep scan', deepSub: 'Slower. Also finds files with no name.',
  how: 'How it works', howSub: 'See what happens to a deleted file, and how Files brings it back.',
  choose: 'Choose what to recover',
};

export const HOW = {
  title: 'How recovery works',
  sub: 'What really happens to a deleted file, and how Files brings it back from the disk.',
  step: (n) => `Step ${n} of 5`,
  tech: 'Technical details',
  play: 'Play', pause: 'Pause', prev: 'Previous step', next: 'Next step',
};

/** The five steps of the explainer: title, subtitle, caption, technical details. */
export const STEPS = [
  ['You delete a file', 'Empty the Trash and it leaves your folders.',
    'You move cat.jpg to the Trash and empty it. It disappears from every folder.',
    'debugfs rm removes the directory entry, sets the inode dtime (deletion time) and clears its bits in the block bitmap.'],
  ['Only the name is erased', 'The space is marked free. The bytes stay.',
    'The disk only crosses out the name and marks the space as free. The picture itself is still on the disk.',
    'Data blocks are not wiped. On this virtual disk the inode keeps its extent list; on a real ext4 disk Linux clears it, so Files also reads the journal and carves free space.'],
  ['The scanner reads the disk', 'Every block, looking for deleted entries.',
    'The scanner reads the raw disk from start to end. It finds the deleted index card and the pieces it points to.',
    'Pass 1: every inode table, looking for inodes with dtime set. Pass 2: the jbd2 journal for older copies. Deep scan: free space for file signatures such as FF D8 FF (JPEG).'],
  ['Pieces are put back together', 'Joined in the right order.',
    'The pieces are copied in the right order into a new file, outside the disk, so nothing on the disk changes.',
    'Each extent (start block, length) is read in logical order and written to a temp file under the scan folder. The type is detected from the first bytes.'],
  ['Checked and restored', 'A fingerprint proves it is the same file.',
    'Files compares the fingerprint of the recovered file with the one saved at upload. Same fingerprint = the exact same file. Then you restore it.',
    'SHA-256 of the result vs the SHA-256 stored at upload: equal = Identical, inode known but different = Damaged, no record = Unknown.'],
].map(([title, sub, caption, tech]) => ({ title, sub, caption, tech }));

/** The words inside the explainer's pictures. */
export const SCENE = {
  folder: 'Pictures', file: 'cat.jpg', trash: 'Trash', empty: 'Empty Trash',
  names: 'Pictures folder — list of names',
  before: 'beach.png → blocks 2–4', cat: 'cat.jpg → blocks 9–13', after: 'dog.png → blocks 17–19',
  stillHere: '↑ cat.jpg\'s bytes are still here, only marked as free space',
  cards: 'Inode table (the disk\'s index cards)',
  card: 'Deleted card #5127: “cat.jpg”, pieces at blocks 9–13',
  blocks: 'Disk blocks — read one by one',
  head: 'The white bar is the scanner reading the raw disk. Orange = pieces of a deleted file.',
  order: 'Pieces are read in the order the index card lists them…',
  joined: '…and joined into one file, saved outside the disk.',
  rebuilt: 'cat.jpg rebuilt', block: (n) => `block ${n}`,
  saved: 'Fingerprint saved at upload:', recovered: 'Fingerprint of recovered file:', print: '9f2c…e41a', same: '✓ Identical',
  early: 'Recover early: a new file can be written over free blocks. Then the old file comes back damaged.',
};

// ---------------------------------------------------------------- live scan

/** Stages of a scan: key, title, share of the progress (normal, deep), the "Now:" sentence. */
export const STAGES = [
  ['open', 'Open the disk', 2, 1.5,
    (c) => `Opening ${c.image} read-only and reading its map: where the index cards, the journal and the file data are.`],
  ['inodes', 'Read index cards', 40, 30,
    () => 'Reading the inode tables, the disk’s index cards (purple). Each card says a file’s name, size and where its pieces are. Cards marked “deleted” are what we look for.'],
  ['extents', 'Follow the pieces', 20, 15,
    (c) => `Following each deleted card to its pieces. Orange squares are pieces of deleted ${c.words} that are still on the disk.`],
  ['journal', 'Check the journal', 18, 13.5,
    () => 'Reading the journal (blue), the disk’s diary of recent changes. It can hold older copies of index cards, which finds files the first pass missed.'],
  ['carve', 'Carve free space', 0, 25,
    () => 'Deep scan: reading every remaining square and looking for the bytes that files start with. Files found this way have no name and no date.'],
  ['verify', 'Verify', 20, 15,
    () => 'Joining the pieces into files outside the disk and comparing each fingerprint with the one saved at upload.'],
].map(([key, title, weight, deepWeight, now]) => ({ key, title, weight, deepWeight, now }));

const pieces = (f) => count(f.extents.reduce((s, x) => s + x[1], 0), 'piece', 'pieces');
export const SCAN = {
  headline: (t) => `Looking for deleted ${t.words}`,
  failed: 'The scan did not finish',
  facts: (m) => `${m.image}, ${binSize(m.totalBlocks * m.blockSize)}, ${num(m.totalBlocks)} blocks of ${binSize(m.blockSize)}. Opened read-only.`,
  map: 'Disk map',
  square: (m) => `One square is ${num(m.blocksPerCell)} blocks (${binSize(m.blocksPerCell * m.blockSize)})`,
  mapLabel: (image, n, t) => `Disk map of ${image}. ${count(n, `deleted ${t.one}`, `deleted ${t.words}`)} found so far.`,
  cards: 'index cards checked', blocks: 'blocks read', found: (t) => `deleted ${t.words} found`,
  list: 'Found so far', what: 'What the scan found',
  none: 'Files show up here as soon as the scan finds them.',
  nothing: 'Nothing to bring back this time. After you delete a file and empty the Trash, a new scan can find it.',
  pieces,
  meta: (f) => (f.foundIn === 'carving' ? `${pieces(f)}, found by its first bytes`
    : `card #${f.inode}, ${pieces(f)}, found in the ${f.foundIn === 'journal' ? 'journal' : 'inode table'}`),
  checking: 'Checking…',
  done: (n, t) => (n ? `${count(n, `deleted ${t.one}`, `deleted ${t.words}`)} found` : `No deleted ${t.words} found`),
  /** "4 identical, 1 damaged." Only identical files are proven whole. */
  split: (by) => {
    const w = ['identical', 'damaged', 'unknown'].filter((k) => by[k]).map((k) => `${num(by[k])} ${k}`).join(', ');
    return w && `${w}.`;
  },
  took: (ms, slowed) => `The real scan took ${seconds(ms)}${slowed ? ', slowed down here so you can follow it' : ''}. Nothing on the disk was changed.`,
  hidden: (n) => `${count(n, 'more file is', 'more files are')} left out, because the same content still exists on the disk.`,
  view: 'View results', skip: 'Skip animation', cancel: 'Cancel', again: 'Try again', log: 'Technical log',
};

/** The words of the disk map's legend, and of a square's tooltip. */
export const LEGEND = (t) => [['meta', 'Disk layout'], ['inodesLit', 'Index cards'], ['journalLit', 'Journal'], ['used', 'Files in use'],
  ['free', 'Free space'], ['mine', `Deleted ${t.one} found`], ...(t.key === 'all' ? [] : [['other', 'Other deleted']]),
  ['over', 'Overwritten'], ['reading', 'Being read']];
const CLASS = { M: 'disk layout (superblock, bitmaps)', I: 'index cards', J: 'journal', U: 'in use', F: 'free' };
export function cellTip(first, last, cls, files) {
  const names = files.slice(0, 2).map((f) => f.name).join(', ') + (files.length > 2 ? ` and ${files.length - 2} more` : '');
  return `Blocks ${num(first)}–${num(last)} · ${CLASS[cls]}${names ? ` · part of ${names} (deleted)` : ''}`
    + (files.some((f) => f.over) ? ' · partly overwritten by a newer file' : '');
}
export const groupLabel = (g) => `Group ${g}`;

// ---------------------------------------------------------------- results

export const RESULTS = {
  show: 'Show deleted',
  summary: (n, ms, deep) => `${n} recovered · ${deep ? 'deep scan' : 'disk scanned'} in ${seconds(ms)}`,
  replay: 'Replay the scan', restoreAll: 'Restore All',
  stale: 'The disk changed since the last scan.',
  staleSub: 'A new or restored file can take the place of deleted ones, so the old results are no longer shown.',
  again: 'Scan again', other: 'Choose another type',
  none: (t) => `No deleted ${t.words} found`,
  noneDeep: 'The deep scan found nothing either.',
  noneSub: 'A deep scan also looks for the bytes that files start with. It is slower, and files found this way have no names.',
  deepScan: 'Deep Scan',
  panel: 'How this file was recovered',
  hint: 'Select a file to see where it was on the disk and how it was recovered.',
  many: (n) => `${n} files selected`,
  where: 'Where it was on the disk', how: 'How it was recovered',
  restoreTo: (folder) => `Restore to ${folder}`, restoreMany: 'Restore', copy: 'Copy',
};

const total = (ev) => ev.extents.reduce((s, x) => s + x[1], 0);
const runs = (ev) => {
  const r = ev.extents.map(([a, n]) => (n === 1 ? num(a) : `${num(a)}–${num(a + n - 1)}`));
  return `${r.length === 1 && ev.extents[0][1] === 1 ? 'block' : 'blocks'} ${r.slice(0, 3).join(', ')}${r.length > 3 ? ` and ${r.length - 3} more runs` : ''}`;
};

/** One sentence under the file's name. */
export function summaryOf(ev) {
  const n = total(ev);
  if (ev.status === 'identical') return 'Found whole. Every piece was still on the disk and the fingerprint matches.';
  if (ev.status === 'damaged') {
    if (!ev.overwrittenBlocks) return 'Found, but its content is no longer the same as when it was deleted. You can still restore what is left.';
    return `Found, but ${ev.overwrittenBlocks === 1 ? 'one of its pieces now belongs' : `${num(ev.overwrittenBlocks)} of its ${num(n)} pieces now belong`} to a newer file. You can still restore what is left.`;
  }
  if (ev.inUseBlocks) return 'Found by its first bytes, in space that a file on the disk uses now. It may be part of a file you still have.';
  return 'Found, but there is no fingerprint on record, so Files cannot prove that it is complete.';
}

/** The caption of the small map. groups: the block groups its pieces are in. */
export function whereOf(ev, groups) {
  const n = total(ev);
  const all = ev.overwrittenCells.length === ev.cells.length; // every square of it has at least one overwritten piece
  let s = `${all ? 'Red' : 'Orange'} ${ev.cells.length === 1 ? 'square' : 'squares'}: its ${count(n, 'piece', 'pieces')} in group ${groups.join(', ')}`;
  if (all) s += `. A newer file took ${num(ev.overwrittenBlocks)} of them.`;
  else if (ev.overwrittenBlocks) s += `. Red: where a newer file took ${count(ev.overwrittenBlocks, 'piece', 'pieces')}.`;
  else if (ev.inUseBlocks) s += ', in space that is in use.';
  else if (ev.status === 'identical') s += ', all still marked free and untouched.';
  else s += ', all marked free.';
  if (ev.foundIn === 'journal') return `${s} Outlined in blue: the older copy of its index card, in the journal.`;
  return ev.foundIn === 'carving' ? `${s} No index card points to them any more.` : `${s} Outlined: the index card that pointed to them.`;
}

/** The five steps of evidence: [title, text, tone] with tone '' | 'good' | 'bad'. when: "today 01:15". */
export function timeline(ev, name, size, when, blockSize) {
  const n = total(ev);
  const bytes = (ev.firstBytes.slice(0, 8).match(/../g) || []).join(' ');
  const type = { unknown: 'no known file type', 'text/source': 'plain text' }[ev.detectedType] || ev.detectedType;
  const card = {
    'inode-table': ['Deleted index card found', `Card #${ev.inode} in the inode table is marked deleted${when ? ` (${when})` : ''}.`],
    journal: ['Index card found in the journal', `An older copy of card #${ev.inode} was in the journal (the disk’s diary of changes). The live card was already cleared.`],
    carving: ['Found by carving: matched the file’s start signature', `No index card was left. Block ${num(ev.extents[0][0])} starts like a ${type} file.`],
  }[ev.foundIn];
  const from = {
    'delete-log': `“${name}” was in ${ev.originalPath === '/' ? 'Home' : ev.originalPath} (from the app’s delete log).`,
    'dir-entry': `“${name}” is from the remains of a deleted folder entry. Which folder is not known.`,
    generated: 'No name was left on the disk, so Files made one up.',
  }[ev.nameFrom];
  const print = {
    identical: ['Fingerprint matches', 'Same SHA-256 as when it was uploaded. This is the exact same file.', 'good'],
    damaged: ['Fingerprint does not match', ev.overwrittenBlocks
      ? 'Part of the file was overwritten by a newer file. It may open with grey bands or not at all.'
      : 'Its content changed after it was deleted, most likely by a newer file that is gone too. It may not open.', 'bad'],
    unknown: ['No fingerprint on record', 'Files never saw this file being deleted, so there is nothing to compare it with.', ''],
  }[ev.status];
  return [[...card, ''], ['Name and folder', from, ''],
    ['Pieces followed', `${count(n, 'piece', 'pieces')} of ${binSize(blockSize)}, ${fmtSize(size)}, ${runs(ev)}.${ev.foundIn === 'carving' ? ' Files assumes they follow each other.' : ''}`, ''],
    ['File type checked', `First bytes ${bytes} (${type}).`, ''], print];
}
