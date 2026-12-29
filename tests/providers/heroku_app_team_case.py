# SPDX-License-Identifier: Apache-2.0
"""A locked app of a team."""
import re

from heroku_app_case import case as app_case


def edit(pattern, value):
    """Change one argument of the organization block."""
    def change(directory):
        path = directory / 'app.tf'
        text, count = re.subn(pattern, value, path.read_text())
        if count != 1:
            raise RuntimeError(f'{count} matches for {pattern}')
        path.write_text(text)
    return change


def case(key):
    base = app_case(key)
    app_id, = base['expected']['heroku_app']
    root, team = f'/apps/{app_id}', {'id': app_id, 'name': 'fixture-team'}
    team_app = f'/teams/apps/{app_id}'
    app_route = base['route']

    def route(method, host, path, query, headers, body):
        answer = app_route(method, host, root if path in (team_app, '/teams/fixture-team/apps') else path, query, headers, body)
        if answer is None or answer[0] != 200:
            return answer
        if path == root:
            return 200, answer[1] | {'team': team, 'organization': team}
        if path == team_app:
            return 200, answer[1] | {'team': {'name': 'fixture-team'}, 'locked': True}
        if path == '/teams/fixture-team/apps':
            return 200, [answer[1]]
        return answer

    def check_hcl(files):
        base['check_hcl'](files)
        if not any(re.search(r'locked\s*= "?true', text) for text in files.values()):
            raise RuntimeError('the app is not locked')

    return dict(base, args=[key, '--resources=app', '--team=fixture-team'], route=route, check_hcl=check_hcl,
                discovery=['/teams/fixture-team/apps', *(path for path in base['discovery'] if path != root)],
                reads=[*base['reads'], team_app],
                # Heroku does not return "personal", so the provider always reads false.
                # Another value replaces the app, and with it the add-on of the app.
                old_states={'unlocked': (edit(r'(locked\s*= "?)true', r'\1false'), 'Plan: 0 to add, 1 to change, 0 to destroy.'),
                            'personal': (edit(r'(personal\s*= "?)false', r'\1true'), 'Plan: 2 to add, 0 to change, 2 to destroy.')})
