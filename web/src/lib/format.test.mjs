import assert from 'node:assert/strict';
import { test } from 'node:test';
import { actorInitial, actorLabel } from './format.js';

test('labels distinguish tokens and declarations, with a compact token name', () => {
	const shared = { actor: 'ai', actorName: 'dev-server-hoardr' };
	assert.equal(actorLabel({ ...shared, actorDetail: 'claude-code' }, 'Clanker'), 'dev-server-hoardr · claude-code');
	assert.equal(actorLabel({ ...shared, actorDetail: 'codex' }, 'Clanker'), 'dev-server-hoardr · codex');
	assert.equal(actorLabel({ ...shared, actorDetail: 'codex' }, 'Clanker', { compact: true }), 'dev-server-hoardr');
	assert.equal(actorLabel(shared, 'Clanker'), 'dev-server-hoardr');
	assert.equal(actorInitial(shared, 'Clanker'), 'D');
	assert.equal(actorLabel({ author: 'ai', actorName: 'builder' }, 'Clanker'), 'builder');
});

test('historical and human rows use the appropriate label', () => {
	assert.equal(actorLabel({ actor: 'ai', actorName: null }, 'Clanker'), 'Clanker');
	assert.equal(actorInitial({ actor: 'ai', actorName: null }, 'Clanker'), 'C');
	assert.equal(actorLabel({ actor: 'human', actorName: 'owner@example.test' }, 'Clanker'), 'you');
	assert.equal(actorInitial({ actor: 'human' }, 'Clanker'), 'Y');
});
