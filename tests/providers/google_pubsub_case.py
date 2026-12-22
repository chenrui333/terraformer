# SPDX-License-Identifier: Apache-2.0
"""Paged Pub/Sub subscriptions and topics with overlapping names and a foreign topic."""
from google_case import PROJECT, adc_case, pages


def case(key):
    host = 'pubsub.googleapis.com'
    root = f'projects/{PROJECT}'
    topics = [{'name': f'{root}/topics/{name}', 'state': 'ACTIVE', 'messageRetentionDuration': '86400s',
               'labels': {'team': name, 'goog-terraform-provisioned': 'true'}}
              for name in ('events', 'receipts')]
    subscriptions = [
        {'name': f'{root}/subscriptions/{name}', 'topic': topic, 'state': 'ACTIVE',
         'ackDeadlineSeconds': 30, 'messageRetentionDuration': '604800s', 'enableMessageOrdering': True,
         'expirationPolicy': {'ttl': '2678400s'}, 'retryPolicy': {'minimumBackoff': '10s', 'maximumBackoff': '60s'},
         'labels': {'team': name, 'tier': ''}}
        for name, topic in [('events', topics[0]['name']), ('invoice', topics[1]['name']),
                            ('external', 'projects/external-fixture/topics/events')]
    ]
    # A delivery error leaves the configuration readable; it must not vanish.
    subscriptions[1]['state'] = 'RESOURCE_ERROR'
    secret = 'fixture-push-credential'
    unsafe = {**subscriptions[0], 'name': f'{root}/subscriptions/unsafe',
              'pushConfig': {'pushEndpoint': f'https://fixture.invalid/push?token={secret}'}}
    deleted = {**subscriptions[0], 'name': f'{root}/subscriptions/orphan', 'topic': '_deleted-topic_'}
    fixture = adc_case(key, 'pubsub', discovery={
        (host, f'/v1/{root}/subscriptions'): pages('subscriptions', [subscriptions[0], deleted], [*subscriptions[1:], unsafe]),
        (host, f'/v1/{root}/topics'): pages('topics', topics[:1], topics[1:]),
    }, reads={(host, '/v1/' + obj['name']): obj for obj in topics + subscriptions}, expected={
        'google_pubsub_subscription': ['events', 'external', 'invoice'],
        'google_pubsub_topic': [f'{PROJECT}/events', f'{PROJECT}/receipts'],
    })
    fixture['sensitive'].append(secret)

    def verify(kind, attrs):
        labels = {'team': attrs['name']} if kind == 'google_pubsub_topic' else {'team': attrs['name'], 'tier': ''}
        if attrs['labels'] != labels:
            raise RuntimeError('Pub/Sub labels are missing from the configuration')
        return attrs['id']

    fixture['identity'] = verify
    return fixture
