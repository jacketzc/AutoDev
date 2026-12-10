"""Print the canonical key for a job label."""

import argparse


def job_key(label):
    return label.strip().lower()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("label")
    print(job_key(parser.parse_args().label))
