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


class RendererTest(unittest.TestCase):
    def test_redaction(self):
        report = review()
        report.update(raw=CANARY, reasons=[CANARY])
        report['nodes'][1].update(type='aws_private_canary', reasons=[CANARY])
        report['coverage'][0]['source'] = CANARY
        page = render.page(report)
        for value in ('PRIVATE_VALUE', 'aws_private_canary', '<img'):
            self.assertNotIn(value, page)
        self.assertIn('duplicate_ownership', page)
        self.assertIn('unrecognized', page)

    def test_local_ids_and_pairs(self):
        page = render.page(bilateral())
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
        page = render.page(report)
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
