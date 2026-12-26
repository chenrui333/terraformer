import json
import unittest

import render


CANARY = '</script><img src=x onerror=alert(1)>PRIVATE_VALUE'


def review():
    return dict(version=1, exit_code=3, reasons=['insufficient_discovery'], impact=None,
                coverage=[dict(type='aws_vpc', source='complete', destination='denied')],
                changes=[dict(type='aws_vpc', source_item=1, field=CANARY, kind='unknown')],
                nodes=[dict(number=1, type='aws_vpc', source_item=1, key=CANARY, states=[1, 2],
                            ownership='account', stage=1, dependents=1, blocked=True,
                            reasons=['duplicate_ownership']),
                       dict(number=2, states=[], ownership='unknown', stage=0, dependents=0,
                            blocked=True, reasons=['inferred_dependency'])],
                edges=[dict(inferred=True, cross_account=True, **{'from': 2, 'to': 1})])


def bilateral():
    report = review()
    target = review()
    target.update(coverage=[], changes=[])
    target['nodes'][0].update(states=[], other_side_states=[2], reasons=['other_side_owner'])
    report['observation'] = dict(completed_at='2026-02-03T10:11:12.123456789+02:00',
                                 account=CANARY, region=CANARY, partition=CANARY, lineages=[CANARY])
    target['observation'] = dict(completed_at='0001-01-01T00:00:00Z')
    report.update(version=2, destination=target,
                  matches=[dict(type='aws_vpc', source_item=1, destination_item=1)])
    return report


def render_page(*args):
    return ''.join(render.page(*args))


class RendererTest(unittest.TestCase):
    def test_redaction(self):
        report = review()
        report.update(raw=CANARY, reasons=[CANARY])
        report['nodes'][1].update(type='aws_private_canary', reasons=[CANARY])
        report['coverage'][0]['source'] = CANARY
        page = render_page(report)
        for value in ('PRIVATE_VALUE', 'aws_private_canary', '<img'):
            self.assertNotIn(value, page)
        self.assertIn('duplicate_ownership', page)
        self.assertIn('unrecognized', page)

    def test_local_ids_and_pairs(self):
        page = render_page(bilateral())
        data = json.loads(page.split('id="data">')[1].split('</script>')[0])
        a, b = data['sides']
        self.assertEqual(a['nodes'][0]['states'], [1, 2])
        self.assertEqual(a['completed'], '2026-02-03 08:11:12 UTC')
        self.assertIsNone(b['completed'])
        self.assertEqual(b['nodes'][0]['states'], [])
        self.assertEqual(b['nodes'][0]['other_side_states'], [2])
        self.assertEqual(b['nodes'][0]['reasons'], ['other_side_owner'])
        self.assertTrue(b['edges'][0]['inferred'])
        self.assertEqual(data['pairs'], [[1, 1]])
        self.assertNotIn('PRIVATE_VALUE', page)

    def test_progress_and_decisions(self):
        report = bilateral()
        report['decisions'] = [
            dict(side='source', node=1, classification='retained', status='active', note=CANARY),
            dict(side='destination', node=1, classification=CANARY, status=CANARY),
            dict(side='source', classification='manual', status='unmatched', key=CANARY)]
        events = [dict(side='source', kind='new_blocker', key=CANARY, type=CANARY, service=CANARY),
                  dict(side='destination', kind=CANARY)]
        diff = dict(version=1, exit_code=2, events=events)
        page = render_page(report, diff)
        self.assertEqual(page, render_page(report, {**diff, 'events': events[::-1]}))
        self.assertNotIn('PRIVATE_VALUE', page)
        data = json.loads(page.split('id="data">')[1].split('</script>')[0])
        left, right = data['sides']
        self.assertTrue(left['nodes'][0]['blocked'])
        self.assertEqual(left['nodes'][0]['decisions'], [['retained', 'active']])
        self.assertEqual(right['nodes'][0]['decisions'], [['unrecognized', 'unrecognized']])
        self.assertEqual(data['unattached'], [[0, 'manual', 'unmatched', 1]])
        self.assertEqual(data['progress']['events'], [['new_blocker', 1, 0], ['unrecognized', 0, 1]])

    def test_recurring_blockers_are_not_changes(self):
        recurring = dict(side='source', kind='recurring_blocker', key=CANARY)
        changed = dict(side='destination', kind='dependencies_changed')
        diff = dict(version=1, exit_code=0, events=[recurring])
        page = render_page(bilateral(), diff)
        self.assertNotIn('PRIVATE_VALUE', page)
        data = json.loads(page.split('id="data">')[1].split('</script>')[0])
        self.assertEqual(data['progress'], dict(code=0, total=1, events=[['recurring_blocker', 1, 0]]))
        for code, events in [(2, []), (2, [recurring]), (3, [recurring]), (0, [recurring, changed])]:
            with self.subTest(code=code, events=events), self.assertRaises(ValueError):
                render.page(bilateral(), dict(version=1, exit_code=code, events=events))

    def test_policy_and_dependency_changes_remain_distinct(self):
        report = bilateral()
        statuses = ['active', 'expired', 'unmatched', 'ambiguous', 'unverified']
        report['reasons'] = ['policy_' + status for status in statuses]
        report['destination']['nodes'][0]['reasons'] = ['policy_ambiguous']
        report['reasons'].append('destination_policy_ambiguous')
        events = [dict(side='source', kind=kind) for kind in
                  ('policy_changed', 'dependencies_changed', 'configuration_changed', 'recurring_blocker')]
        page = render_page(report, dict(version=1, exit_code=2, events=events))
        data = json.loads(page.split('id="data">')[1].split('</script>')[0])
        self.assertEqual(data['sides'][0]['reasons'], report['reasons'])
        self.assertEqual(data['sides'][1]['nodes'][0]['reasons'], ['policy_ambiguous'])
        self.assertEqual(data['progress']['events'], [
            ['configuration_changed', 1, 0], ['dependencies_changed', 1, 0],
            ['policy_changed', 1, 0], ['recurring_blocker', 1, 0]])

    def test_invalid_supplements(self):
        diff = dict(version=1, exit_code=0, events=[])
        self.assertEqual(render.progress_summary(diff)['total'], 0)
        for report, progress in [(review(), diff), (bilateral(), review()),
                                 (bilateral(), {**diff, 'exit_code': 1}),
                                 (bilateral(), {**diff, 'version': 2}),
                                 (bilateral(), dict(version=1, exit_code=2,
                                                    events=[dict(side=CANARY, kind='new_blocker')]))]:
            with self.assertRaises(ValueError):
                render.page(report, progress)
        for node in (True, 0, 3, CANARY):
            with self.assertRaises(ValueError):
                render.page({**review(), 'decisions': [
                    dict(side='source', node=node, classification='manual', status='active')]})

    def test_reject_invalid_time(self):
        with self.assertRaises(ValueError):
            render.page({**review(), 'observation': {'completed_at': CANARY}})

    def test_duplicate_keys(self):
        for text in ('{"version":1,"version":2}', r'{"nodes":[{"key":1,"k\u0065y":2}]}'):
            with self.assertRaises(ValueError):
                render.parse(text)

    def test_catalog_labels(self):
        report = review()
        report['nodes'][0]['type'] = 'aws_vpc'
        report['coverage'][0]['type'] = '../aws_vpc'
        report['types'] = ['../aws_vpc']
        page = render_page(report)
        self.assertIn('aws_vpc', page)
        self.assertNotIn('../aws_vpc', page)

    def test_reject_other_state_text(self):
        report = bilateral()
        report['destination']['nodes'][0]['other_side_states'] = [CANARY]
        with self.assertRaises(ValueError):
            render.page(report)

    def test_reject_malformed(self):
        for change in (dict(version=3), dict(version=2), dict(exit_code=False),
                       dict(destination=review()), dict(nodes=[]), dict(edges=[{}])):
            with self.subTest(change=change), self.assertRaises(ValueError):
                render.page({**review(), **change})
        report = bilateral()
        report['destination']['nodes'][0]['states'] = [CANARY]
        with self.assertRaises(ValueError):
            render.page(report)
