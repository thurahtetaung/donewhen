<script>
	import { api } from '$lib/api.js';
	import { allIssues, states } from '$lib/store.js';
	import { issueHref, issueLinkLabel, issueLinkTitle } from '$lib/issuekeys.js';
	import { showToast } from '$lib/ui.js';
	import StateIcon from './StateIcon.svelte';
	import { Plus, X } from '@lucide/svelte';

	let { issue, list = [], which = 'blockedBy', onchanged } = $props();
	let adding = $state(false);
	let saving = $state(false);
	let query = $state('');
	let inputEl = $state(null);

	const editable = $derived(which !== 'blocking');
	const stateOf = (b) => b.workspaceId === issue.workspaceId ? $states.find((s) => s.name === b.state) : null;

	async function save(keys) {
		if (saving) return;
		saving = true;
		try {
			await api.updateIssue(issue.id, { [which]: keys });
			await onchanged();
		} catch (e) {
			showToast(e.message, 'error');
		} finally {
			saving = false;
		}
	}
	const remove = (key) => save(list.map((b) => b.key).filter((k) => k !== key));
	function add(key) {
		adding = false;
		query = '';
		if (!list.some((b) => b.key === key)) save([...list.map((b) => b.key), key]);
	}

	const q = $derived(query.trim().toLowerCase());
	const matches = $derived(
		q
			? $allIssues
					.filter((i) => i.id !== issue.id && !list.some((b) => b.id === i.id))
					.filter((i) => i.key.toLowerCase().includes(q) || i.title.toLowerCase().includes(q))
					.slice(0, 8)
			: []
	);
	function open() {
		adding = true;
		queueMicrotask(() => inputEl?.focus());
	}
	function onKey(e) {
		if (e.key === 'Escape') {
			adding = false;
			query = '';
		} else if (e.key === 'Enter') {
			e.preventDefault();
			const ref = query.trim();
			if (/^(?:[A-Za-z0-9][A-Za-z0-9-]*\/)?[A-Za-z][A-Za-z0-9]*-\d+$/.test(ref)) add(ref);
			else if (matches[0]) add(matches[0].key);
		}
	}
</script>

<div class="bl">
	{#each list as b (b.id)}
		<span class="chip" class:hard={which !== 'references'} class:done={b.done} class:review={b.state === 'In Review'} title={issueLinkTitle(b, issue.workspaceId)}>
			{#if b.noAccess}
				<span class="go"><span class="k">{issueLinkLabel(b, issue.workspaceId)}</span></span>
			{:else}
				<a class="go" href={issueHref(b.key)}>
					{#if b.category}<StateIcon category={b.category} color={stateOf(b)?.color} />{/if}
					<span class="k">{issueLinkLabel(b, issue.workspaceId)}</span>
					<span class="link-title">{b.title}</span>
				</a>
			{/if}
			{#if editable}
				<button class="x" disabled={saving} onclick={() => remove(b.key)} aria-label="Remove {b.key}"><X size={11} strokeWidth={2.4} /></button>
			{/if}
		</span>
	{/each}
	{#if editable}
		<span class="add">
			{#if adding}
				<input class="input" bind:this={inputEl} bind:value={query} onkeydown={onKey} onblur={() => setTimeout(() => (adding = false), 150)}
					placeholder="Ticket key or title…" />
				{#if matches.length}
					<div class="menu">
						{#each matches as m (m.id)}
							<button onmousedown={(e) => (e.preventDefault(), add(m.key))}><span class="k">{m.key}</span>{m.title}</button>
						{/each}
					</div>
				{/if}
			{:else}
				<button class="addbtn" disabled={saving} onclick={open}><Plus size={12} strokeWidth={2.4} />{which === 'references' ? 'reference' : 'blocker'}</button>
			{/if}
		</span>
	{/if}
</div>

<style>
	.bl {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
		align-items: center;
	}
	.chip {
		display: inline-flex;
		align-items: center;
		border: 1px solid var(--line);
		border-radius: var(--r-sm);
		background: var(--surface);
	}
	.chip.hard {
		border-color: color-mix(in srgb, var(--st-blocked) 40%, var(--line));
	}
	.chip.review {
		border-color: color-mix(in srgb, var(--st-done) 40%, var(--line));
	}
	.chip.done {
		border-color: var(--line);
		opacity: 0.7;
	}
	.go {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		background: none;
		border: none;
		padding: 2px 7px;
		color: var(--ink);
		min-width: 0;
		text-decoration: none;
	}
	.k {
		font-family: var(--mono);
		font-size: var(--t-sm);
	}
	.chip.done .k {
		text-decoration: line-through;
		color: var(--ink-3);
	}
	.x {
		display: inline-flex;
		background: none;
		border: none;
		padding: 2px 5px 2px 0;
		color: var(--ink-3);
		opacity: 0;
	}
	.chip:hover .x,
	.x:focus-visible {
		opacity: 1;
	}
	.x:hover {
		color: var(--danger);
	}
	.link-title {
		font-size: var(--t-sm);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.add {
		position: relative;
	}
	.addbtn {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		background: none;
		border: 1px dashed var(--line);
		border-radius: var(--r-sm);
		color: var(--ink-3);
		padding: 2px 8px;
		font-size: var(--t-sm);
	}
	.addbtn:hover {
		color: var(--ink);
		border-color: var(--ink-3);
	}
	input {
		padding: 3px 8px;
		width: 200px;
	}
	.menu {
		position: absolute;
		top: calc(100% + 4px);
		left: 0;
		z-index: 40;
		width: 320px;
		background: var(--surface);
		border: 1px solid var(--line);
		border-radius: var(--r-lg);
		box-shadow: var(--shadow-2);
		padding: 4px;
		display: flex;
		flex-direction: column;
	}
	.menu button {
		display: flex;
		gap: 8px;
		align-items: baseline;
		background: none;
		border: none;
		text-align: left;
		padding: 6px 8px;
		border-radius: var(--r-sm);
		font-size: var(--t-sm);
		color: var(--ink);
		overflow: hidden;
		white-space: nowrap;
		text-overflow: ellipsis;
	}
	.menu button:hover {
		background: var(--hover);
	}
	.menu .k {
		color: var(--ink-3);
		flex: none;
	}
</style>
